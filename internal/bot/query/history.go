package query

import bz "github.com/StarRainer/botzone-cli/internal/botzone"

// Version identifies a published version. A nil Disabled means the platform
// omitted its status, which has a distinct representation in saved previews.
type Version struct {
	ID       string
	Disabled *bool
}

// VersionHistory is indexed by the zero-based publication number.
type VersionHistory []Version

// PreviousID returns the ID immediately before the latest publication.
// An empty string means that no earlier version exists.
func (history VersionHistory) PreviousID() string {
	if len(history) < 2 {
		return ""
	}
	return history[len(history)-2].ID
}

// publicDetails validates the fields needed to identify an active Bot before
// a write or leaderboard check. It never sends the session cookie.
func publicDetails(client *bz.Client, id string) (bz.Object, error) {
	info, err := DetailsForBot(client, id, false)
	if err != nil {
		return nil, err
	}
	_, scoreOK := info["score"].(float64)
	valid := bz.ValidID(info.String("game_id")) &&
		bz.ValidID(info.String("author_id")) &&
		scoreOK &&
		info["deleted"] == false &&
		len(VersionRows(info)) > 0
	for _, k := range []string{"ranked", "simple_io", "persistent", "open_source"} {
		if _, ok := info[k].(bool); !ok {
			valid = false
		}
	}
	if !valid {
		return nil, bz.Invalid("The Bot metadata is incomplete or the Bot was deleted. Cannot verify online status.")
	}
	return info, nil
}

// Public returns a validated public summary of the latest version.
func Public(client *bz.Client, id string) (bz.Object, error) {
	info, err := publicDetails(client, id)
	if err != nil {
		return nil, err
	}
	return latest(info)
}

// PublicWithHistory reads the summary and history from a single public response.
// The history stays separate so it cannot leak into the command's JSON summary.
func PublicWithHistory(client *bz.Client, id string) (bz.Object, VersionHistory, error) {
	info, err := publicDetails(client, id)
	if err != nil {
		return nil, nil, err
	}
	rows := VersionRows(info)
	history := make(VersionHistory, len(rows))
	for i, row := range rows {
		history[i].ID = row.String("version_id")
		if row["disabled"] != nil {
			disabled, ok := row["disabled"].(bool)
			if !ok {
				return nil, nil, bz.Invalid("Invalid version status.")
			}
			history[i].Disabled = &disabled
		}
	}
	summary, err := latest(info)
	return summary, history, err
}
