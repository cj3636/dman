package config

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
)

func buildTrackEntryList(strList []string) []TrackEntry {
	var out []TrackEntry
	for _, s := range strList {
		out = append(out, TrackEntry{Path: s})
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
	return buildTrackEntryList(DefaultTrack)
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
