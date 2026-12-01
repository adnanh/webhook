//go:build !webhook && !hub

package app

import "embed"

//go:embed configtemplates/*.yaml
var configurationTemplates embed.FS

const configProfiles = "global|hub|agent|both"

func buildTemplateCatalog(catalog []configTemplateInfo) []configTemplateInfo { return catalog }

func readConfigurationTemplate(name string) ([]byte, error) {
	return configurationTemplates.ReadFile("configtemplates/" + name + ".yaml")
}
