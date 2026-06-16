package config

import (
	"os"
)

type ClientConfig struct {
	Hostname string `yaml:"hostname" json:"hostname"`
}

type HostConfig struct {
	Aliases []string `yaml:"aliases" json:"aliases"`
	Tags    []string `yaml:"tags" json:"tags"`
}

type TagCondition struct {
	Any []string `yaml:"any,omitempty" json:"any,omitempty"`
	All []string `yaml:"all,omitempty" json:"all,omitempty"`
}

func contains(slice []string, val string) bool {
	for _, item := range slice {
		if item == val {
			return true
		}
	}
	return false
}

func (tc *TagCondition) Evaluate(activeTags []string) bool {
	if tc == nil {
		return true
	}

	if len(tc.All) > 0 {
		for _, req := range tc.All {
			if !contains(activeTags, req) {
				return false
			}
		}
	}
	if len(tc.Any) > 0 {
		matchedAny := false
		for _, req := range tc.Any {
			if contains(activeTags, req) {
				matchedAny = true
				break
			}
		}
		if !matchedAny {
			return false
		}
	}
	return true
}

func ResolveHost(client ClientConfig, hosts map[string]HostConfig) (physical string, logical string, tags []string) {
	physical = client.Hostname
	if physical == "" || physical == "auto" {
		hn, err := os.Hostname()
		if err == nil {
			physical = hn
		} else {
			physical = "unknown"
		}
	}

	logical = physical
	for name, hc := range hosts {
		if physical == name {
			return physical, name, hc.Tags
		}
		for _, alias := range hc.Aliases {
			if alias == physical {
				return physical, name, hc.Tags
			}
		}
	}
	return physical, logical, []string{}
}
