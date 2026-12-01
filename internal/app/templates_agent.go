//go:build agent && !hub && !webhook

package app

import "embed"

//go:embed configtemplates/agent/*.yaml configtemplates/hook.yaml configtemplates/context.yaml
var configurationTemplates embed.FS

const configProfiles = "agent"
const defaultConfigProfile = "agent"

func buildTemplateCatalog(catalog []configTemplateInfo) []configTemplateInfo {
	out := []configTemplateInfo{}
	for _, item := range catalog {
		switch item.Name {
		case "global":
			item.Purpose = "Agent Hook 来源、执行、日志及私有控制配置"
			out = append(out, item)
		case "agent", "network-agent", "hook", "hooks", "context":
			out = append(out, item)
		}
	}
	return out
}
func readConfigurationTemplate(name string) ([]byte, error) {
	switch name {
	case "global", "network-agent":
		return configurationTemplates.ReadFile("configtemplates/agent/" + name + ".yaml")
	default:
		return configurationTemplates.ReadFile("configtemplates/" + name + ".yaml")
	}
}
