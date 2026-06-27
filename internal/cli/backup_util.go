package cli

import (
	"bytes"
	"fmt"
	"net/http"

	"git.tyss.io/cj3636/dman/internal/config"
)

func addAuthHeader(req *http.Request, c *config.Config) {
	if tok := c.AuthTokenValue(); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
}

func createServerBackup(c *config.Config, desc string) error {
	body := []byte(fmt.Sprintf(`{"description": "%s"}`, desc))
	req, _ := http.NewRequest("POST", c.ServerURL+"/backups", bytes.NewReader(body))
	addAuthHeader(req, c)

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
