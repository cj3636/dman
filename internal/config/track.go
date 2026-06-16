package config

import (
	"gopkg.in/yaml.v3"
)

type TrackEntry struct {
	Path string       `yaml:"path" json:"path"`
	Tags TagCondition `yaml:"tags,omitempty" json:"tags,omitempty"`
}

func (t *TrackEntry) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind == yaml.ScalarNode {
		t.Path = value.Value
		return nil
	}

	type rawTrackEntry struct {
		Path string       `yaml:"path"`
		Tags TagCondition `yaml:"tags,omitempty"`
	}
	var raw rawTrackEntry
	if err := value.Decode(&raw); err != nil {
		return err
	}

	t.Path = raw.Path
	t.Tags = raw.Tags
	return nil
}

func (t TrackEntry) MarshalYAML() (interface{}, error) {
	if len(t.Tags.All) == 0 && len(t.Tags.Any) == 0 {
		return t.Path, nil
	}
	return map[string]interface{}{
		"path": t.Path,
		"tags": t.Tags,
	}, nil
}
