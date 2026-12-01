//go:build hub && !webhook && !agent

package app

import "embed"

//go:embed configtemplates/hub/*.yaml configtemplates/network-hub.yaml
var configurationTemplates embed.FS

const defaultConfigProfile = "hub"

const configProfiles = "hub"

func buildTemplateCatalog(catalog []configTemplateInfo) []configTemplateInfo {
	out := []configTemplateInfo{}
	for _, item := range catalog {
		switch item.Name {
		case "global":
			item.Purpose = "Hub 公共监听、日志与访问控制配置"
			out = append(out, item)
		case "hub", "network-hub":
			out = append(out, item)
		case "admin", "tls":
			item.Use = "与 global/hub 组合"
			out = append(out, item)
		}
	}
	return out
}
func readConfigurationTemplate(name string) ([]byte, error) {
	if name == "network-hub" {
		return configurationTemplates.ReadFile("configtemplates/network-hub.yaml")
	}
	return configurationTemplates.ReadFile("configtemplates/hub/" + name + ".yaml")
}
