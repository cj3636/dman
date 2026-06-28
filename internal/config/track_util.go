package config

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
)

func TrackEntries(paths []string) []TrackEntry {
	out := make([]TrackEntry, 0, len(paths))
	for _, path := range paths {
		out = append(out, TrackEntry{Path: path})
	}
	return out
}

func effectiveTrack(userTrack, globalTrack []TrackEntry) []TrackEntry {
	if len(userTrack) > 0 {
		return userTrack
	}
	if len(globalTrack) > 0 {
		return globalTrack
	}
	return DefaultTrackEntries()
}

func validateTrackList(list []TrackEntry, scope string) error {
	hasInclude := false
	for _, entry := range list {
		p := strings.TrimSpace(entry.Path)
		if p == "" {
			continue
		}
		if strings.HasPrefix(p, "!") {
			p = strings.TrimPrefix(p, "!")
		} else {
			hasInclude = true
		}
		if ok := doublestar.ValidatePattern(filepath.ToSlash(p)); !ok {
			return fmt.Errorf("invalid %s entry %q: failed glob validation", scope, entry.Path)
		}
	}
	if !hasInclude {
		return fmt.Errorf("%s must contain at least one non-exclusion pattern", scope)
	}
	return nil
}

func normalizeTrackList(in []TrackEntry) []TrackEntry {
	seen := map[string]struct{}{}
	var out []TrackEntry
	for _, entry := range in {
		p := strings.TrimSpace(entry.Path)
		if p == "" {
			continue
		}
		// note: we ignore duplicate tags here and just deduplicate by paths?
		// for simplicity we deduplicate completely identical strings, but for objects we'll use Path
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		entry.Path = p
		out = append(out, entry)
	}
	return out
}

func FilterTrackByTags(list []TrackEntry, activeTags []string) []string {
	var out []string
	for _, entry := range list {
		if entry.Tags.Evaluate(activeTags) {
			out = append(out, entry.Path)
		}
	}
	return out
}
