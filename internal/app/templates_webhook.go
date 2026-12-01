//go:build webhook && !agent

package app

import "embed"

//go:embed configtemplates/webhook/*.yaml configtemplates/hook.yaml configtemplates/context.yaml
var configurationTemplates embed.FS

const defaultConfigProfile = "global"

const configProfiles = "global"

func buildTemplateCatalog(catalog []configTemplateInfo) []configTemplateInfo {
	var supported []configTemplateInfo
	for _, item := range catalog {
		switch item.Name {
		case "global", "hook", "hooks", "context":
			supported = append(supported, item)
		case "admin", "tls":
			item.Use = "与 global 组合，或合入已有总配置"
			supported = append(supported, item)
		}
	}
	return supported
}

func readConfigurationTemplate(name string) ([]byte, error) {
	switch name {
	case "global", "admin", "tls":
		return configurationTemplates.ReadFile("configtemplates/webhook/" + name + ".yaml")
	default:
		return configurationTemplates.ReadFile("configtemplates/" + name + ".yaml")
	}
}
