package model

type BackupConfig struct {
	Enabled         bool `yaml:"enabled" json:"enabled"`
	BeforePublish   bool `yaml:"before_publish" json:"before_publish"`
	BeforeInstall   bool `yaml:"before_install" json:"before_install"`
	BeforePrune     bool `yaml:"before_prune" json:"before_prune"`
	BeforeDelete    bool `yaml:"before_delete" json:"before_delete"`
	BeforeRestore   bool `yaml:"before_restore" json:"before_restore"`
	BeforeMigration bool `yaml:"before_migration" json:"before_migration"`
	BeforeImport    bool `yaml:"before_import" json:"before_import"`
}
