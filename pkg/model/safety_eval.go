package model

import (
	"errors"
	"fmt"
)

type ValidationResult struct {
	Warnings []string
	Refused  bool
	Reason   string
}

func (res *ValidationResult) Warn(msg string) {
	res.Warnings = append(res.Warnings, msg)
}

func (res *ValidationResult) Refuse(msg string, a ...interface{}) {
	res.Refused = true
	res.Reason = fmt.Sprintf(msg, a...)
}

func (res *ValidationResult) Error() error {
	if res.Refused {
		return errors.New("operation refused: " + res.Reason)
	}
	return nil
}
