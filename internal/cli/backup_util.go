package cli

import (
	"bytes"
	"fmt"
	"net/http"

	"git.tyss.io/cj3636/dman/internal/config"
)

func createServerBackup(c *config.Config, desc string) error {
	body := []byte(fmt.Sprintf(`{"description": "%s"}`, desc))
	req, _ := http.NewRequest("POST", c.ServerURL+"/backups", bytes.NewReader(body))
	if c.AuthToken != "" {
		req.Header.Set("Authorization", "Bearer "+c.AuthToken)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("failed to create server backup: %d", resp.StatusCode)
	}
	return nil
}
