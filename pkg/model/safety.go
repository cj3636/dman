package model

type Limits struct {
	Enabled                 bool  `yaml:"enabled" json:"enabled"`
	MaxFileSize             int64 `yaml:"max_file_size" json:"max_file_size"`
	MaxTransferSize         int64 `yaml:"max_transfer_size" json:"max_transfer_size"`
	MaxExtractedSize        int64 `yaml:"max_extracted_size" json:"max_extracted_size"`
	MaxFileCount            int   `yaml:"max_file_count" json:"max_file_count"`
	MaxPathLength           int   `yaml:"max_path_length" json:"max_path_length"`
	MaxOperationDuration    int64 `yaml:"max_operation_duration" json:"max_operation_duration"`
	MaxConcurrentOperations int   `yaml:"max_concurrent_operations" json:"max_concurrent_operations"`
}

type SafetyThresholds struct {
	MaxChangePercentage   float64 `yaml:"max_change_percentage,omitempty" json:"max_change_percentage,omitempty"`
	MaxDeletePercentage   float64 `yaml:"max_delete_percentage,omitempty" json:"max_delete_percentage,omitempty"`
	MaxBytesChangePercent float64 `yaml:"max_bytes_change_percent,omitempty" json:"max_bytes_change_percent,omitempty"`
	MaxIndividualFileSize int64   `yaml:"max_individual_file_size,omitempty" json:"max_individual_file_size,omitempty"`
	MaxTotalTransferSize  int64   `yaml:"max_total_transfer_size,omitempty" json:"max_total_transfer_size,omitempty"`
}

type Safety struct {
	Enabled bool             `yaml:"enabled" json:"enabled"`
	Warn    SafetyThresholds `yaml:"warn" json:"warn"`
	Refuse  SafetyThresholds `yaml:"refuse" json:"refuse"`
}
