package plan

import (
	"fmt"
	"git.tyss.io/cj3636/dman/internal/config"
	"git.tyss.io/cj3636/dman/pkg/model"
)

func EvaluateSafety(cfg *config.Config, p *model.OperationPlan, localInv []model.InventoryItem, serverTotalFiles int, serverTotalBytes int64) *model.ValidationResult {
	res := &model.ValidationResult{}

	// Evaluate ordinary resource limits
	if cfg.Limits.Enabled {
		if cfg.Limits.MaxFileCount > 0 && (len(p.FilesToCreate)+len(p.FilesToUpdate)+len(p.FilesToDelete) > cfg.Limits.MaxFileCount) {
			res.Refuse("transaction file count exceeds max_file_count limit")
			return res
		}
		if cfg.Limits.MaxTransferSize > 0 && p.BytesTransferred > cfg.Limits.MaxTransferSize {
			res.Refuse("transaction transfer size exceeds max_transfer_size limit")
			return res
		}

		for _, f := range append(p.FilesToCreate, p.FilesToUpdate...) {
			if cfg.Limits.MaxFileSize > 0 && f.Size > cfg.Limits.MaxFileSize {
				res.Refuse("file %s size %d exceeds max_file_size limit", f.Path, f.Size)
				return res
			}
			if cfg.Limits.MaxPathLength > 0 && len(f.Path) > cfg.Limits.MaxPathLength {
				res.Refuse("file %s path length %d exceeds max_path_length limit", f.Path, len(f.Path))
				return res
			}
		}
	}

	// Abnormal delta safety checks
	if cfg.Safety.Enabled {
		localBytes := int64(0)
		for _, item := range localInv {
			localBytes += item.Size
		}

		if len(localInv) == 0 || serverTotalFiles == 0 {
			// Initial sync, skip abnormal delta warnings
			return res
		}

		var totalFiles int
		var totalBytes int64
		if p.Operation == "publish" || p.Operation == "publish+prune" || p.Operation == "upload" {
			totalFiles = len(localInv)
			totalBytes = localBytes
		} else {
			totalFiles = serverTotalFiles
			totalBytes = serverTotalBytes
		}

		if totalFiles == 0 {
			totalFiles = 1
		}
		if totalBytes == 0 {
			totalBytes = 1
		}

		changesCount := len(p.FilesToCreate) + len(p.FilesToUpdate) + len(p.FilesToDelete)
		deleteCount := len(p.FilesToDelete)

		changePct := float64(changesCount) / float64(totalFiles) * 100
		deletePct := float64(deleteCount) / float64(totalFiles) * 100
		bytesPct := float64(p.BytesTransferred) / float64(totalBytes) * 100

		evalThresholds := func(tv, rv float64, actual float64, name string) {
			if rv > 0 && actual >= rv {
				res.Refuse("%s percentage (%.1f%%) exceeds refusal threshold (%.1f%%)", name, actual, rv)
			} else if tv > 0 && actual >= tv {
				res.Warn(fmt.Sprintf("%s percentage (%.1f%%) exceeds warning threshold (%.1f%%)", name, actual, tv))
			}
		}

		evalThresholds(cfg.Safety.Warn.MaxChangePercentage, cfg.Safety.Refuse.MaxChangePercentage, changePct, "change")
		if !res.Refused {
			evalThresholds(cfg.Safety.Warn.MaxDeletePercentage, cfg.Safety.Refuse.MaxDeletePercentage, deletePct, "delete")
		}
		if !res.Refused {
			evalThresholds(cfg.Safety.Warn.MaxBytesChangePercent, cfg.Safety.Refuse.MaxBytesChangePercent, bytesPct, "bytes change")
		}
		if !res.Refused {
			if cfg.Safety.Refuse.MaxTotalTransferSize > 0 && p.BytesTransferred >= cfg.Safety.Refuse.MaxTotalTransferSize {
				res.Refuse("transfer size exceeds safety refusal max_total_transfer_size")
			} else if cfg.Safety.Warn.MaxTotalTransferSize > 0 && p.BytesTransferred >= cfg.Safety.Warn.MaxTotalTransferSize {
				res.Warn("transfer size exceeds safety warning max_total_transfer_size")
			}
		}

		for _, f := range append(p.FilesToCreate, p.FilesToUpdate...) {
			if cfg.Safety.Refuse.MaxIndividualFileSize > 0 && f.Size >= cfg.Safety.Refuse.MaxIndividualFileSize {
				res.Refuse("file %s size %d exceeds safety refusal max_individual_file_size", f.Path, f.Size)
				return res
			} else if cfg.Safety.Warn.MaxIndividualFileSize > 0 && f.Size >= cfg.Safety.Warn.MaxIndividualFileSize {
				res.Warn(fmt.Sprintf("file %s size %d exceeds safety warning max_individual_file_size", f.Path, f.Size))
			}
		}
	}

	return res
}
