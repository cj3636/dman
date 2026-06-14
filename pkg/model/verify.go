package model

type VerifyRequest struct {
	Level   string `json:"level"`  // "quick", "full"
	Target  string `json:"target"` // "all", "user", "path", "backup", "backend"
	User    string `json:"user,omitempty"`
	Path    string `json:"path,omitempty"`
	Backup  string `json:"backup,omitempty"`
	Backend string `json:"backend,omitempty"`
	Repair  bool   `json:"repair"`
	DryRun  bool   `json:"dry_run"`
}

type VerifyResult struct {
	TotalChecked int      `json:"total_checked"`
	Valid        int      `json:"valid"`
	Invalid      int      `json:"invalid"`
	Warnings     []string `json:"warnings"`
	Errors       []string `json:"errors"`
	Repaired     int      `json:"repaired"`
}
