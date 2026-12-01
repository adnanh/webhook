package app

// roleConfigInspection contains only the decisions needed by common config
// checks. It exposes neither transport objects nor resolved credentials.
type roleConfigInspection struct {
	mode           string
	usesLocalHooks bool
}
