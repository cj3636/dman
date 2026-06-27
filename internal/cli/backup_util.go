package cli

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"strings"

	"git.tyss.io/cj3636/dman/internal/config"
)

func addAuthHeader(req *http.Request, c *config.Config) {
	if tok := c.AuthTokenValue(); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
}

func responseStatusError(op string, resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	msg := strings.TrimSpace(string(body))
	if msg == "" {
		msg = resp.Status
	}
	return fmt.Errorf("%s failed: HTTP %d: %s", op, resp.StatusCode, msg)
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
		return responseStatusError("create server backup", resp)
	}
	return nil
}
