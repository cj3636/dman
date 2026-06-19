package opplan

import "fmt"

type SafetyThresholds struct {
	WarnChangePercent   float64 `yaml:"warn_change_percent" json:"warn_change_percent"`
	RefuseChangePercent float64 `yaml:"refuse_change_percent" json:"refuse_change_percent"`
	WarnDeletePercent   float64 `yaml:"warn_delete_percent" json:"warn_delete_percent"`
	RefuseDeletePercent float64 `yaml:"refuse_delete_percent" json:"refuse_delete_percent"`
	WarnBytesPercent    float64 `yaml:"warn_bytes_percent" json:"warn_bytes_percent"`
	RefuseBytesPercent  float64 `yaml:"refuse_bytes_percent" json:"refuse_bytes_percent"`
	WarnFileSize        int64   `yaml:"warn_file_size" json:"warn_file_size"`
	RefuseFileSize      int64   `yaml:"refuse_file_size" json:"refuse_file_size"`
	WarnTransferSize    int64   `yaml:"warn_transfer_size" json:"warn_transfer_size"`
	RefuseTransferSize  int64   `yaml:"refuse_transfer_size" json:"refuse_transfer_size"`
}

func DefaultSafetyThresholds() SafetyThresholds {
	return SafetyThresholds{
		WarnChangePercent:   50,
		RefuseChangePercent: 95,
		WarnDeletePercent:   25,
		RefuseDeletePercent: 80,
		WarnBytesPercent:    50,
		RefuseBytesPercent:  95,
		WarnFileSize:        100 * 1024 * 1024,
		RefuseFileSize:      1024 * 1024 * 1024,
		WarnTransferSize:    500 * 1024 * 1024,
		RefuseTransferSize:  5 * 1024 * 1024 * 1024,
	}
}

func (t SafetyThresholds) WithDefaults() SafetyThresholds {
	defaults := DefaultSafetyThresholds()
	if t.WarnChangePercent == 0 {
		t.WarnChangePercent = defaults.WarnChangePercent
	}
	if t.RefuseChangePercent == 0 {
		t.RefuseChangePercent = defaults.RefuseChangePercent
	}
	if t.WarnDeletePercent == 0 {
		t.WarnDeletePercent = defaults.WarnDeletePercent
	}
	if t.RefuseDeletePercent == 0 {
		t.RefuseDeletePercent = defaults.RefuseDeletePercent
	}
	if t.WarnBytesPercent == 0 {
		t.WarnBytesPercent = defaults.WarnBytesPercent
	}
	if t.RefuseBytesPercent == 0 {
		t.RefuseBytesPercent = defaults.RefuseBytesPercent
	}
	if t.WarnFileSize == 0 {
		t.WarnFileSize = defaults.WarnFileSize
	}
	if t.RefuseFileSize == 0 {
		t.RefuseFileSize = defaults.RefuseFileSize
	}
	if t.WarnTransferSize == 0 {
		t.WarnTransferSize = defaults.WarnTransferSize
	}
	if t.RefuseTransferSize == 0 {
		t.RefuseTransferSize = defaults.RefuseTransferSize
	}
	return t
}

type SafetyResult struct {
	InitialSync bool
	Refused     bool
}

func EvaluateSafety(plan *Plan, thresholds SafetyThresholds, allowLargeDelta bool) SafetyResult {
	thresholds = thresholds.WithDefaults()
	result := SafetyResult{}
	existingFiles := len(plan.Updates) + len(plan.Deletes) + len(plan.Unchanged)
	changedFiles := len(plan.Creates) + len(plan.Updates) + len(plan.Deletes)
	result.InitialSync = existingFiles == 0 && len(plan.Creates) > 0 && len(plan.Updates) == 0 && len(plan.Deletes) == 0

	largest := int64(0)
	for _, action := range append(append([]FileAction{}, plan.Creates...), plan.Updates...) {
		if action.Bytes > largest {
			largest = action.Bytes
		}
	}
	if largest >= thresholds.RefuseFileSize {
		refuse(plan, allowLargeDelta, &result, fmt.Sprintf("large individual file: %d bytes exceeds refusal threshold %d", largest, thresholds.RefuseFileSize))
	} else if largest >= thresholds.WarnFileSize {
		plan.Warnings = append(plan.Warnings, fmt.Sprintf("large individual file: %d bytes exceeds warning threshold %d", largest, thresholds.WarnFileSize))
	}
	if plan.BytesTransferred >= thresholds.RefuseTransferSize {
		refuse(plan, allowLargeDelta, &result, fmt.Sprintf("large transfer: %d bytes exceeds refusal threshold %d", plan.BytesTransferred, thresholds.RefuseTransferSize))
	} else if plan.BytesTransferred >= thresholds.WarnTransferSize {
		plan.Warnings = append(plan.Warnings, fmt.Sprintf("large transfer: %d bytes exceeds warning threshold %d", plan.BytesTransferred, thresholds.WarnTransferSize))
	}
	if result.InitialSync || existingFiles == 0 || plan.Operation == "upload" || plan.Operation == "download" {
		return result
	}
	changePct := percent(changedFiles, existingFiles)
	deletePct := percent(len(plan.Deletes), existingFiles)
	existingBytes := plan.TotalResultingSize - sumBytes(plan.Creates)
	if existingBytes < 0 {
		existingBytes = 0
	}
	bytesPct := percent64(plan.BytesTransferred, existingBytes)
	checkPercent(plan, allowLargeDelta, &result, "changed files", changePct, thresholds.WarnChangePercent, thresholds.RefuseChangePercent)
	checkPercent(plan, allowLargeDelta, &result, "deleted files", deletePct, thresholds.WarnDeletePercent, thresholds.RefuseDeletePercent)
	checkPercent(plan, allowLargeDelta, &result, "changed bytes", bytesPct, thresholds.WarnBytesPercent, thresholds.RefuseBytesPercent)
	return result
}

func refuse(plan *Plan, allow bool, result *SafetyResult, message string) {
	if allow {
		plan.Warnings = append(plan.Warnings, message+"; allowed by --allow-large-delta")
		return
	}
	plan.Errors = append(plan.Errors, message+"; use --allow-large-delta to override")
	result.Refused = true
}

func checkPercent(plan *Plan, allow bool, result *SafetyResult, label string, got, warn, refuseAt float64) {
	if got >= refuseAt {
		refuse(plan, allow, result, fmt.Sprintf("abnormal delta: %.1f%% of %s exceeds refusal threshold %.1f%%", got, label, refuseAt))
	} else if got >= warn {
		plan.Warnings = append(plan.Warnings, fmt.Sprintf("abnormal delta: %.1f%% of %s exceeds warning threshold %.1f%%", got, label, warn))
	}
}

func percent(n, d int) float64 {
	if d <= 0 {
		return 0
	}
	return float64(n) * 100 / float64(d)
}

func percent64(n, d int64) float64 {
	if d <= 0 {
		return 0
	}
	return float64(n) * 100 / float64(d)
}

func sumBytes(actions []FileAction) int64 {
	var total int64
	for _, action := range actions {
		total += action.Bytes
	}
	return total
}
