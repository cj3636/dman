package config

import (
	"bytes"
	"strconv"

	"gopkg.in/yaml.v3"
)

// ExampleYAML returns a deterministic, complete example of the canonical
// configuration schema. Default-valued fields are sourced from defaults.go.
func ExampleYAML() ([]byte, error) {
	document := &yaml.Node{
		Kind: yaml.DocumentNode,
		Content: []*yaml.Node{
			mappingNode(
				yamlField("server_url", stringNode(DefaultServerURL), "HTTP(S) base URL used by publish and install clients."),
				yamlField("listen", stringNode(DefaultListen), "Server listen address in host:port form."),
				yamlField("data_dir", stringNode(DefaultDataDir), "Flat-file server data directory. Relative values resolve beside this config file."),
				yamlField("token", stringNode(DefaultToken), "Plaintext bearer token or an env:NAME reference."),
				yamlField("timeout", stringNode(DefaultTimeout.String()), "Positive timeout applied separately to planning and execution."),
				yamlField("max_file_size", integerNode(DefaultMaxFileSize), "Maximum bytes allowed for one file."),
				yamlField("max_operation_size", integerNode(DefaultMaxOperationSize), "Maximum total bytes allowed for one operation."),
				yamlField("users", mappingNode(
					yamlField("alice", mappingNode(
						yamlField("home", stringNode("/home/alice"), "Local home directory. Relative paths resolve beside this config file; ~ and ~/... are supported."),
						yamlField("paths", sequenceNode(
							stringNode(".bashrc"),
							stringNode(".gitconfig"),
							stringNode(".config/nvim/**"),
						), "Explicit relative paths or glob patterns to synchronize."),
					), "Logical user name shared by publishing and installing machines."),
				), "At least one user with a nonempty home and explicit paths is required."),
			),
		},
	}
	document.Content[0].HeadComment = "dman configuration\nUnknown fields, duplicate keys, and additional YAML documents are rejected."

	var output bytes.Buffer
	encoder := yaml.NewEncoder(&output)
	encoder.SetIndent(2)
	if err := encoder.Encode(document); err != nil {
		return nil, err
	}
	if err := encoder.Close(); err != nil {
		return nil, err
	}
	return output.Bytes(), nil
}

type exampleField struct {
	name    string
	value   *yaml.Node
	comment string
}

func yamlField(name string, value *yaml.Node, comment string) exampleField {
	return exampleField{name: name, value: value, comment: comment}
}

func mappingNode(fields ...exampleField) *yaml.Node {
	node := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	for _, field := range fields {
		key := stringNode(field.name)
		key.HeadComment = field.comment
		node.Content = append(node.Content, key, field.value)
	}
	return node
}

func sequenceNode(values ...*yaml.Node) *yaml.Node {
	return &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: values}
}

func stringNode(value string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}
}

func integerNode(value int64) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.FormatInt(value, 10)}
}
