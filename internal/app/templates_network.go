//go:build !webhook && !hub && !agent

package app

import "embed"

//go:embed configtemplates/*.yaml
var configurationTemplates embed.FS

const defaultConfigProfile = "global"

const configProfiles = "global|hub|agent|both"

func buildTemplateCatalog(catalog []configTemplateInfo) []configTemplateInfo { return catalog }

func readConfigurationTemplate(name string) ([]byte, error) {
	return configurationTemplates.ReadFile("configtemplates/" + name + ".yaml")
}
