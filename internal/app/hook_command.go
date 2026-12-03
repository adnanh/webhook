//go:build !hub

package app

import (
	"fmt"
	"io"
	"io/ioutil"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/xtulnx/webhook/internal/hook"
)

func executeHook(h *hook.Hook, r *hook.Request, waitForCommand bool, release func()) (string, error) {
	return executeHookWithLogger(h, r, waitForCommand, release, log.Printf)
}

func executeHookWithLogger(h *hook.Hook, r *hook.Request, waitForCommand bool, release func(), printf func(string, ...interface{})) (string, error) {
	return executeHookWithOutputLimit(h, r, waitForCommand, release, printf, *commandOutputLimit)
}

func executeHookWithOutputLimit(h *hook.Hook, r *hook.Request, waitForCommand bool, release func(), printf func(string, ...interface{}), outputLimit int) (string, error) {
	return executeHookWithIdentityDefaults(h, r, waitForCommand, release, printf, outputLimit, *commandUser, *commandGroup)
}

func executeHookWithIdentityDefaults(h *hook.Hook, r *hook.Request, waitForCommand bool, release func(), printf func(string, ...interface{}), outputLimit int, defaultUser, defaultGroup string) (string, error) {
	defer release()
	if r.RawRequest != nil && r.RawRequest.MultipartForm != nil {
		defer func() {
			if err := r.RawRequest.MultipartForm.RemoveAll(); err != nil && !os.IsNotExist(err) {
				printf("[%s] error removing multipart form temp files [%s]", r.ID, err)
			}
		}()
	}

	var errors []error
	username, group := h.EffectiveCommandIdentity(defaultUser, defaultGroup)
	identity, err := resolveCommandIdentity(username, group)
	if err != nil {
		printf("[%s] error preparing command identity: %s", r.ID, err)
		return "", err
	}

	// check the command exists
	var lookpath string
	if filepath.IsAbs(h.ExecuteCommand) || h.CommandWorkingDirectory == "" {
		lookpath = h.ExecuteCommand
	} else {
		lookpath = filepath.Join(h.CommandWorkingDirectory, h.ExecuteCommand)
	}

	cmdPath, err := exec.LookPath(lookpath)
	if err != nil {
		printf("[%s] error in %s", r.ID, err)

		// check if parameters specified in execute-command by mistake
		if strings.IndexByte(h.ExecuteCommand, ' ') != -1 {
			s := strings.Fields(h.ExecuteCommand)[0]
			printf("[%s] use 'pass-arguments-to-command' to specify args for '%s'", r.ID, s)
		}

		return "", err
	}

	ctx, cancel, useContext, err := hookExecutionContext(h, r, waitForCommand)
	if err != nil {
		printf("[%s] error preparing command execution: %s", r.ID, err)
		return "", err
	}
	defer cancel()

	var cmd *exec.Cmd
	if useContext {
		cmd = exec.CommandContext(ctx, cmdPath)
	} else {
		cmd = exec.Command(cmdPath)
	}
	cmd.WaitDelay = time.Second
	configureCommandCancellation(cmd)
	identity.configure(cmd)
	cmd.Dir = h.CommandWorkingDirectory

	cmd.Args, errors = h.ExtractCommandArguments(r)
	for _, err := range errors {
		printf("[%s] error extracting command arguments: %s\n", r.ID, err)
	}
	if len(errors) != 0 {
		return "", fmt.Errorf("command argument mapping failed")
	}

	var envs []string
	envs, errors = h.ExtractCommandArgumentsForEnv(r)

	for _, err := range errors {
		printf("[%s] error extracting command arguments for environment: %s\n", r.ID, err)
	}
	if len(errors) != 0 {
		return "", fmt.Errorf("command environment mapping failed")
	}

	files, errors := h.ExtractCommandArgumentsForFile(r)

	for _, err := range errors {
		printf("[%s] error extracting command arguments for file: %s\n", r.ID, err)
	}
	if len(errors) != 0 {
		return "", fmt.Errorf("command file mapping failed")
	}
	defer func() {
		for _, file := range files {
			if file.File != nil {
				_ = file.File.Close()
				if err := os.Remove(file.File.Name()); err != nil && !os.IsNotExist(err) {
					printf("[%s] error removing file %s [%s]", r.ID, file.File.Name(), err)
				}
			}
		}
	}()

	for i := range files {
		tmpfile, err := ioutil.TempFile(h.CommandWorkingDirectory, files[i].EnvName)
		if err != nil {
			printf("[%s] error creating temp file [%s]", r.ID, err)
			return "", fmt.Errorf("create command input file: %w", err)
		}
		files[i].File = tmpfile
		if err := identity.prepareFile(tmpfile); err != nil {
			return "", fmt.Errorf("prepare command input owner: %w", err)
		}
		printf("[%s] writing env %s file %s", r.ID, files[i].EnvName, tmpfile.Name())
		if _, err := tmpfile.Write(files[i].Data); err != nil {
			printf("[%s] error writing file %s [%s]", r.ID, tmpfile.Name(), err)
			return "", fmt.Errorf("write command input file: %w", err)
		}
		if err := tmpfile.Close(); err != nil {
			printf("[%s] error closing file %s [%s]", r.ID, tmpfile.Name(), err)
			return "", fmt.Errorf("close command input file: %w", err)
		}

		envs = append(envs, files[i].EnvName+"="+tmpfile.Name())
	}

	if h.KeepFileEnvironment && r.RawRequest != nil && r.RawRequest.MultipartForm != nil {
		for k, v := range r.RawRequest.MultipartForm.File {
			env_name := hook.EnvNamespace + "FILE_" + strings.ToUpper(k)
			f, err := v[0].Open()
			if err != nil {
				printf("[%s] error open form %s file [%s]", r.ID, k, err)
				return "", fmt.Errorf("open uploaded command input: %w", err)
			}
			if f1, ok := f.(*os.File); ok && identity == nil {
				printf("[%s] temporary file %s", r.ID, f1.Name())
				_ = f1.Close()
				files = append(files, hook.FileParameter{File: f1, EnvName: env_name})
				envs = append(envs,
					env_name+"="+f1.Name(),
					hook.EnvNamespace+"FILENAME_"+strings.ToUpper(k)+"="+v[0].Filename,
				)
				continue
			}
			tempDir := ""
			if identity != nil {
				tempDir = h.CommandWorkingDirectory
			}
			tmpfile, err := os.CreateTemp(tempDir, ".hook-"+r.ID+"-"+k+"-*")
			if err != nil {
				_ = f.Close()
				printf("[%s] error creating temp file [%s]", r.ID, err)
				return "", fmt.Errorf("create uploaded command input: %w", err)
			}
			printf("[%s] writing env %s file %s", r.ID, env_name, tmpfile.Name())
			if err := identity.prepareFile(tmpfile); err != nil {
				_ = f.Close()
				_ = tmpfile.Close()
				_ = os.Remove(tmpfile.Name())
				return "", fmt.Errorf("prepare uploaded command input owner: %w", err)
			}
			if _, err = io.Copy(tmpfile, f); err != nil {
				printf("[%s] error writing file %s [%s]", r.ID, tmpfile.Name(), err)
				_ = f.Close()
				_ = tmpfile.Close()
				_ = os.Remove(tmpfile.Name())
				return "", fmt.Errorf("copy uploaded command input: %w", err)
			}
			if err := tmpfile.Close(); err != nil {
				printf("[%s] error closing file %s [%s]", r.ID, tmpfile.Name(), err)
				_ = os.Remove(tmpfile.Name())
				return "", fmt.Errorf("close uploaded command input: %w", err)
			}
			_ = f.Close()
			files = append(files, hook.FileParameter{File: tmpfile, EnvName: env_name})
			envs = append(envs,
				env_name+"="+tmpfile.Name(),
				hook.EnvNamespace+"FILENAME_"+strings.ToUpper(k)+"="+v[0].Filename,
			)
		}
	}

	// Build the child environment without mutating the service environment: Hook
	// execution and configuration reloads may run concurrently.
	inheritEnvironment := *commandInheritEnvironment
	if h.CommandInheritEnvironment != nil {
		inheritEnvironment = *h.CommandInheritEnvironment
	}
	cmd.Env = []string{}
	if inheritEnvironment {
		cmd.Env = os.Environ()
	}
	cmd.Env = append(append(cmd.Env, identity.environment()...), envs...)

	envNames := make([]string, 0, len(envs))
	for _, env := range envs {
		name, _, _ := strings.Cut(env, "=")
		envNames = append(envNames, name)
	}
	printf("[%s] executing %s (%s) with %d arguments and environment variables %q using %s as cwd\n", r.ID, h.ExecuteCommand, cmd.Path, len(cmd.Args)-1, envNames, cmd.Dir)

	output := &commandOutput{limit: outputLimit}
	cmd.Stdout, cmd.Stderr = output, output
	err = runHookCommand(cmd)
	if ctx.Err() != nil && cmd.Process != nil && cmd.Cancel != nil {
		// The direct child may have exited while descendants still held its
		// output pipes, before os/exec's context watcher invoked Cancel.
		_ = cmd.Cancel()
	}
	out := output.String()
	if output.truncated {
		out += "\n[webhook: command output truncated]\n"
		printf("[%s] command output exceeded %d bytes; capture truncated", r.ID, outputLimit)
	}

	printf("[%s] command output: %s\n", r.ID, out)

	if err != nil {
		printf("[%s] error occurred: %+v\n", r.ID, err)
	}

	printf("[%s] finished handling %s\n", r.ID, h.ID)

	return out, err
}
