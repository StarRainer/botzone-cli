package bot

import (
	"bytes"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/StarRainer/botzone-cli/internal/bot/query"
	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/fileio"
)

// readSource reads one regular UTF-8 source file up to 4 MiB and rejects links, empty
// text and embedded NUL bytes before a preview can be approved.
func readSource(path string) ([]byte, error) {
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() {
		return nil, bz.Invalid("Provide one prepared source file. Directories and links are not accepted.")
	}
	data, err := fileio.ReadLocal(path, 4<<20)
	if err != nil {
		return nil, err
	}
	if !utf8.Valid(data) ||
		bytes.IndexByte(data, 0) >= 0 ||
		strings.TrimSpace(strings.TrimPrefix(string(data), "\ufeff")) == "" {
		return nil, bz.Invalid("The source is empty, contains binary data or exceeds 4 MiB.")
	}
	return data, nil
}

var fileExtension = regexp.MustCompile(`^\.[A-Za-z0-9_-]{1,16}$`)

// releasePlan binds a submission to the account, source digest and expected version.
// Creation uses the requested settings, while publishing
// inherits the current Bot's settings.
func releasePlan(client *bz.Client, target botTarget, request Request, data []byte) (bz.Object, error) {
	form, err := parseControls(target.html)
	if err != nil {
		return nil, err
	}
	if !form.complete() {
		return nil, bz.Invalid("Could not recognize the Bot submission form.")
	}
	for _, k := range []string{"source", "id", "code", "description"} {
		if form.disabled[k] {
			return nil, bz.Invalid("The source, target or description field is disabled. Submission stopped.")
		}
	}
	bots, err := query.Inventory(target.html)
	if err != nil {
		return nil, err
	}
	var plan bz.Object
	if request.Action == "create" {
		report := form.checks(bots, request)
		reasons := []string{}
		checks := report.Map("checks")
		for _, k := range checkOrder {
			if v, ok := checks[k]; ok && v != true {
				reasons = append(reasons, k)
			}
		}
		if len(reasons) > 0 {
			return nil, bz.Invalid("Creation checks failed (" + strings.Join(reasons, ", ") + "). Run botzone bot check for details.")
		}
		game := strings.TrimSpace(request.Game)
		plan = bz.Object{
			"bot_id":           nil,
			"game":             game,
			"game_id":          report["game_id"],
			"name":             strings.TrimSpace(request.Name),
			"language":         request.Language,
			"simple_io":        request.Protocol == "simple",
			"persistent":       request.Persistent,
			"open_source":      request.Public,
			"base_version_id":  nil,
			"expected_version": 0,
			"description":      game,
		}
	} else {
		if _, err := query.SingleBot(bots, request.BotID); err != nil {
			return nil, err
		}
		// Recovery will need the entire history. Reject unverifiable older
		// versions before the new source can be submitted.
		live, _, err := query.PublicWithHistory(client, request.BotID)
		if err != nil {
			return nil, err
		}
		if err = query.CheckListing(bots, live); err != nil {
			return nil, err
		}
		if live["author_id"] != target.accountID ||
			live["disabled"] != false ||
			!slices.Equal(matching(bots, live.String("game_id"), live.String("name")), []string{request.BotID}) {
			return nil, bz.Invalid("The remote owner, game, name or version status does not match.")
		}
		if request.Public && live["open_source"] != true {
			return nil, bz.Invalid("Publishing a new version cannot make private source code public.")
		}
		plan = settings(live).With(bz.Subset(live, "bot_id", "game", "game_id", "name"))
		plan.With(bz.Object{
			"language":         live["latest_extension"],
			"base_version_id":  live["version_id"],
			"base_description": live["description"],
			"expected_version": live.Int("version") + 1,
		})
	}
	if !form.compilers[plan.String("language")] {
		return nil, bz.Invalid("Could not identify the Botzone compiler ID.")
	}
	if request.Description != nil {
		plan["description"] = strings.TrimSpace(*request.Description)
	}
	if plan.String("description") == "" || utf8.RuneCountInString(plan.String("description")) > 100 {
		return nil, bz.Invalid("Use --description with 1 to 100 characters.")
	}
	filename := "submission"
	if ext := filepath.Ext(request.Source); fileExtension.MatchString(ext) && ext != filepath.Base(request.Source) {
		filename += ext
	}
	return plan.With(fileio.Metadata(data)).With(bz.Object{
		"action":     request.Action,
		"account_id": target.accountID,
		"filename":   filename,
	}), nil
}

// submission builds the multipart body and its content type.
// Only creation sends the game, compiler and switches because a new version uses the
// existing Bot's configuration.
func submission(plan bz.Object, data []byte) ([]byte, string, error) {
	fields := url.Values{
		"id":          {plan.String("bot_id")},
		"description": {plan.String("description")},
		"code":        {""},
	}
	if plan["bot_id"] == nil {
		fields.Set("name", plan.String("name"))
		fields.Set("game", plan.String("game_id"))
		fields.Set("extension", plan.String("language"))
		values, err := bz.SwitchFields(plan)
		if err != nil {
			return nil, "", err
		}
		for k, v := range values {
			fields[k] = v
		}
	}
	return bz.FileForm(fields, "source", plan.String("filename"), data, "")
}
