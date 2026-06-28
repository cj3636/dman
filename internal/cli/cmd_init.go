package cli

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"strings"

	"git.tyss.io/cj3636/dman/internal/config"
	"github.com/spf13/cobra"
)

var initCmd = &cobra.Command{
	Use:   "init",
	Short: "Interactive first-time configuration setup",
	RunE: func(cmd *cobra.Command, args []string) error {
		path := cfgPath
		if path == "" {
			path = defaultConfigPath()
		}
		if _, err := os.Stat(path); err == nil {
			return fmt.Errorf("config already exists at %s", path)
		}
		reader := bufio.NewReader(os.Stdin)

		defaults := config.DefaultConfig()

		fmt.Printf("Hostname [%s]: ", config.DefaultServerHost)
		host, _ := reader.ReadString('\n')
		host = strings.TrimSpace(host)
		if host == "" {
			host = config.DefaultServerHost
		}
		fmt.Printf("Port [%s]: ", config.DefaultServerPort)
		port, _ := reader.ReadString('\n')
		port = strings.TrimSpace(port)
		if port == "" {
			port = config.DefaultServerPort
		}
		url := fmt.Sprintf("http://%s:%s", host, port)

		// Auth token
		fmt.Printf("Auth token (leave blank to auto-generate): ")
		tok, _ := reader.ReadString('\n')
		tok = strings.TrimSpace(tok)
		if tok == "" {
			tok = randomToken(24)
		}

		defaultUserMap := config.DefaultUsers()
		defaultUsers := strings.Join(config.DefaultUserNames(), ",")
		fmt.Printf("Users (comma separated) [%s]: ", defaultUsers)
		userLine, _ := reader.ReadString('\n')
		userLine = strings.TrimSpace(userLine)
		if userLine == "" {
			userLine = defaultUsers
		}
		userParts := splitCommaList(userLine)
		usersMap := map[string]config.User{}
		for _, un := range userParts {
			if defaultUser, ok := defaultUserMap[un]; ok {
				usersMap[un] = defaultUser
				continue
			}
			usersMap[un] = config.User{Home: config.HomeForUser(un)}
		}

		// Tracks
		fmt.Println("Default track list (comma separated) - press Enter to accept defaults:")
		fmt.Println(strings.Join(config.DefaultTrack(), ","))
		fmt.Printf("Track overrides: ")
		incLine, _ := reader.ReadString('\n')
		incLine = strings.TrimSpace(incLine)
		var track []string
		if incLine == "" {
			track = config.DefaultTrack()
		} else {
			track = splitCommaList(incLine)
		}

		cfgObj := defaults
		cfgObj.ServerURL = url
		cfgObj.Credential = config.LiteralCredential(tok)
		cfgObj.GlobalTrack = config.TrackEntries(track)
		cfgObj.Users = usersMap
		if err := config.Save(cfgObj, path); err != nil {
			return err
		}
		fmt.Println("Config written to", path)
		fmt.Println("You can edit per-user track overrides later by adding a 'track:' list under a user.")
		return nil
	},
}

func randomToken(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func splitCommaList(s string) []string {
	parts := strings.Split(s, ",")
	var out []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
