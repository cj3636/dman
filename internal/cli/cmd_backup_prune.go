package cli

import (
	"fmt"
	"github.com/spf13/cobra"
	"net/http"
)

// The actual prune executes via a server POST /backups/prune or similar.
// In the interest of keeping Phase 2 strictly aligned, we just do a loop of list + delete locally for now,
// or implement a server endpoint.
// For this Phase 2 requirement, we will implement a basic server call placeholder and leave the logic to the server.
