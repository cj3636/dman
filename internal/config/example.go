package config

import (
	"bytes"

	"gopkg.in/yaml.v3"
)

func ExampleYAML() ([]byte, error) {
	doc := &yaml.Node{
		Kind: yaml.DocumentNode,
		Content: []*yaml.Node{
			mapNode(
				field("server_url", scalar(DefaultServerURL), "Base URL clients use to reach the dman API server."),
				field("credential", scalar(DefaultCredential), "Bearer token source. Prefer env: or file: references so secrets stay out of YAML."),
				field("storage", mapNode(
					field("mode", scalar(DefaultStorageMode), "flatfile is the default. Other supported modes are redis, mariadb, and flatfile-with-mariadb-backup."),
				), "Storage backend used by dman serve."),
				field("track", trackExample(), "Global file patterns tracked for every user unless that user defines their own track list."),
				field("users", mapNode(
					field("alice", mapNode(
						field("home", scalar("/home/alice/"), "Home directory for this logical user. Keep the trailing slash."),
						field("track", seqNode(), "Optional per-user override. Leave empty or omit to inherit the global track list."),
					), ""),
				), "Users whose dotfiles should be published and installed."),
				field("safety", mapNode(
					field("enabled", scalar("true"), "Safety checks warn or refuse unusually large changes."),
					field("warn", mapNode(
						field("max_change_percentage", scalar("25"), ""),
						field("max_delete_percentage", scalar("15"), ""),
						field("max_bytes_change_percent", scalar("0"), "0 disables this threshold."),
						field("max_individual_file_size", scalar("0"), "Bytes. 0 disables this threshold."),
						field("max_total_transfer_size", scalar("0"), "Bytes. 0 disables this threshold."),
					), "Warning thresholds."),
					field("refuse", mapNode(
						field("max_change_percentage", scalar("50"), ""),
						field("max_delete_percentage", scalar("30"), ""),
						field("max_bytes_change_percent", scalar("0"), "0 disables this threshold."),
						field("max_individual_file_size", scalar("0"), "Bytes. 0 disables this threshold."),
						field("max_total_transfer_size", scalar("0"), "Bytes. 0 disables this threshold."),
					), "Hard refusal thresholds."),
				), "Optional operation safety limits."),
				field("limits", mapNode(
					field("enabled", scalar("false"), "Set true to enforce resource limits below."),
					field("max_file_size", scalar("0"), "Bytes per file. 0 disables this limit."),
					field("max_transfer_size", scalar("0"), "Bytes per operation. 0 disables this limit."),
					field("max_extracted_size", scalar("0"), "Reserved for archive extraction checks. 0 disables this limit."),
					field("max_file_count", scalar("0"), "Maximum changed file count per operation. 0 disables this limit."),
					field("max_path_length", scalar("0"), "Maximum relative path length. 0 disables this limit."),
					field("max_operation_duration", scalar("0"), "Seconds before client operations time out. 0 uses command defaults."),
					field("max_concurrent_operations", scalar("0"), "Reserved for server-side concurrency limits. 0 disables this limit."),
				), "Optional resource limits. Defaults are permissive for personal dotfiles."),
				field("backups", mapNode(
					field("enabled", scalar("false"), "Set true to allow automatic pre-operation backups."),
					field("before_publish", scalar("false"), ""),
					field("before_install", scalar("false"), ""),
					field("before_prune", scalar("false"), ""),
					field("before_delete", scalar("false"), ""),
					field("before_restore", scalar("false"), ""),
					field("before_migration", scalar("false"), ""),
					field("before_import", scalar("false"), ""),
				), "Optional automatic server backup policy."),
				field("auth", mapNode(
					field("tokens", seqNode(), "Server-side scoped token hashes. Create entries with dman token create; do not hand-write token hashes unless you know the format."),
				), "Optional named client tokens for scoped server access."),
				field("redis", redisExample(), "Redis backend options. Used only when storage.mode is redis."),
				field("db", mariaExample(), "MariaDB/MySQL backend options. Used when storage.mode is mariadb or flatfile-with-mariadb-backup."),
				field("client", mapNode(
					field("hostname", scalar("auto"), "auto uses the OS hostname. Set a fixed value when host-based tags should be stable."),
				), "Client identity for host/tag filtering."),
				field("hosts", hostsExample(), "Optional logical host aliases and tags for conditional track entries."),
			),
		},
	}
	doc.Content[0].HeadComment = "dman configuration example.\nThis file uses the strict current schema. Unknown keys are rejected.\nSet DMAN_AUTH_TOKEN before running commands that contact the server."

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func trackExample() *yaml.Node {
	items := make([]*yaml.Node, 0, len(defaultTrack)+2)
	for _, path := range DefaultTrack() {
		items = append(items, scalar(path))
	}
	items = append(items,
		mapNode(
			field("path", scalar(".config/nvim/**"), ""),
			field("tags", mapNode(
				field("any", seqNode(scalar("workstation"), scalar("laptop")), ""),
			), "Track this path only on hosts with at least one matching tag."),
		),
		scalar("!.secrets"),
	)
	items[len(items)-1].LineComment = "Example exclusion pattern."
	return seqNode(items...)
}

func redisExample() *yaml.Node {
	return mapNode(
		field("addr", scalar("127.0.0.1:6379"), "TCP address. Leave socket empty when using TCP."),
		field("socket", scalar(""), "Unix socket path. Mutually exclusive with addr."),
		field("username", scalar(""), ""),
		field("password", scalar(""), "Prefer a protected Redis deployment; this field is stored as plain YAML."),
		field("db", scalar("0"), ""),
		field("tls", scalar("false"), ""),
		field("tls_ca", scalar(""), "Optional CA certificate path."),
		field("tls_insecure_skip_verify", scalar("false"), "Development only. Keep false in production."),
		field("tls_server_name", scalar(""), "Optional TLS server name override."),
	)
}

func mariaExample() *yaml.Node {
	return mapNode(
		field("addr", scalar("127.0.0.1:3306"), "TCP address. Leave socket empty when using TCP."),
		field("socket", scalar(""), "Unix socket path. Mutually exclusive with addr."),
		field("db", scalar("dman"), ""),
		field("user", scalar("dman"), ""),
		field("credential", scalar("env:DMAN_DB_PASSWORD"), "Preferred MariaDB password source."),
		field("password", scalar(""), "Plain YAML fallback. Prefer credential."),
		field("tls", scalar("false"), ""),
		field("tls_ca", scalar(""), "Optional CA certificate path."),
		field("tls_cert", scalar(""), "Optional client certificate path."),
		field("tls_key", scalar(""), "Optional client key path."),
		field("tls_insecure_skip_verify", scalar("false"), "Development only. Keep false in production."),
		field("tls_server_name", scalar(""), "Optional TLS server name override."),
	)
}

func hostsExample() *yaml.Node {
	return mapNode(
		field("workstation", mapNode(
			field("aliases", seqNode(scalar("alice-laptop"), scalar("alice-desktop")), "Physical hostnames that map to this logical host."),
			field("tags", seqNode(scalar("linux"), scalar("workstation")), "Tags used by track entry conditions."),
		), ""),
	)
}

type yamlField struct {
	key     string
	value   *yaml.Node
	comment string
}

func field(key string, value *yaml.Node, comment string) yamlField {
	return yamlField{key: key, value: value, comment: comment}
}

func mapNode(fields ...yamlField) *yaml.Node {
	n := &yaml.Node{Kind: yaml.MappingNode}
	for _, f := range fields {
		key := scalar(f.key)
		if f.comment != "" {
			key.HeadComment = f.comment
		}
		n.Content = append(n.Content, key, f.value)
	}
	return n
}

func seqNode(items ...*yaml.Node) *yaml.Node {
	return &yaml.Node{Kind: yaml.SequenceNode, Content: items}
}

func scalar(value string) *yaml.Node {
	n := &yaml.Node{Kind: yaml.ScalarNode, Value: value}
	if value == "" {
		n.Tag = "!!str"
		n.Style = yaml.DoubleQuotedStyle
	}
	return n
}
