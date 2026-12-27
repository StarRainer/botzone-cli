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
	ops "github.com/StarRainer/botzone-cli/internal/operations"
	opstate "github.com/StarRainer/botzone-cli/internal/state"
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

var checkOrder = []string{
	"form",
	"game",
	"name_length",
	"name_available",
	"description",
	"switches",
	"language",
	"protocol",
	"account",
	"no_pending",
	"source",
}

// checkPending checks for unresolved writes against the proposed name and each
// existing Bot with that name. The caller holds the account lock.
func checkPending(client *bz.Client, folder, accountID, gameID, name string, conflicts []string) error {
	if err := ops.EnsureAvailable(folder, accountID, "", gameID, name, ""); err != nil {
		return err
	}
	for _, botID := range conflicts {
		if err := ops.EnsureAvailable(folder, accountID, botID, gameID, name, ""); err != nil {
			return err
		}
		if err := ops.CheckLadder(client, accountID, botID); err != nil {
			return err
		}
	}
	return nil
}

// Check reports creation blockers without reserving a preview. A missing
// source file argument allows callers to discover supported compilers first.
func Check(client *bz.Client, request Request) (bz.Object, error) {
	if (request.Language != "" || request.Protocol != "") && request.Source == "" {
		return nil, bz.Invalid("For a full check, provide the language, protocol and source file together.")
	}
	html, accountID, err := client.Listing("")
	if err != nil {
		return nil, err
	}
	form, err := parseControls(html)
	if err != nil {
		return nil, err
	}
	bots, err := query.Inventory(html)
	if err != nil {
		return nil, err
	}
	result := form.checks(bots, request)
	checks := result.Map("checks")
	checks["account"] = true
	if err = ops.CheckLadder(client, accountID, ""); err != nil {
		return nil, err
	}
	folder, err := client.AccountDirectory("bot", accountID)
	if err != nil {
		return nil, err
	}
	gameID, name := result.String("game_id"), strings.TrimSpace(request.Name)
	checks["no_pending"] = nil
	conflicts := result["conflicts"].([]string)
	if gameID != "" {
		// A lock failure prevents the check itself. Only a completed lookup
		// can classify a pending operation as a creation blocker.
		lock, err := opstate.Exclusive(folder)
		if err != nil {
			return nil, err
		}
		err = checkPending(client, folder, accountID, gameID, name, conflicts)
		lock.Close()
		if err != nil && bz.ErrorCode(err) == "" {
			return nil, err
		}
		checks["no_pending"] = err == nil
	}
	checks["source"] = nil
	if request.Source != "" {
		source, err := readSource(request.Source)
		checks["source"] = err == nil
		if err == nil {
			result.With(fileio.Metadata(source))
		}
	}
	blockers := []string{}
	complete := request.Source != ""
	for _, k := range checkOrder {
		if checks[k] == false {
			blockers = append(blockers, k)
		}
		if checks[k] == nil {
			complete = false
		}
	}
	return result.With(bz.Object{
		"action":             "check",
		"account_id":         accountID,
		"game":               strings.TrimSpace(request.Game),
		"name":               name,
		"dry_run":            true,
		"language":           bz.OrNull(request.Language),
		"protocol":           bz.OrNull(request.Protocol),
		"persistent":         request.Persistent,
		"open_source":        request.Public,
		"blockers":           blockers,
		"complete":           complete,
		"ready_to_create":    complete && len(blockers) == 0,
		"only_name_conflict": complete && slices.Equal(blockers, []string{"name_available"}) && len(conflicts) == 1,
		"ready_to_submit":    false,
	}), nil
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
		live, err := query.Public(client, request.BotID, false)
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

// reconcileBot checks a saved submission against the original arguments and verifies
// its remote outcome. An ambiguous record across accounts requires an operation ID.
func reconcileBot(client *bz.Client, target botTarget, request Request) (bz.Object, error) {
	plan := target.state.Map("plan")
	if request.Action == "create" &&
		(request.Language != plan["language"] ||
			(request.Protocol == "simple") != plan["simple_io"] ||
			request.Persistent != plan["persistent"] ||
			request.Public != plan["open_source"]) {
		return nil, bz.Invalid("Use the original creation arguments or look up the operation ID with botzone bot pending.")
	}
	if request.Action != "repair" {
		if request.Description != nil && strings.TrimSpace(*request.Description) != plan["description"] {
			return nil, bz.Invalid("Check the original submission arguments.")
		}
		folders, err := os.ReadDir(filepath.Dir(target.dir))
		if err != nil {
			return nil, err
		}
		for _, dir := range folders {
			if !dir.IsDir() ||
				dir.Name() == target.accountID {
				continue
			}
			otherRecord := filepath.Join(filepath.Dir(target.dir), dir.Name(), filepath.Base(target.path))
			if _, err := os.Lstat(otherRecord); err == nil || !os.IsNotExist(err) {
				return nil, bz.Invalid("Multiple accounts may have the same target. Use botzone bot pending and verify by operation ID.")
			}
		}
	}
	out, err := confirmRelease(client, target)
	if err != nil {
		return nil, err
	}
	return out.With(bz.Object{"reconciled": true}), nil
}

// Release handles creation, publishing and settings repair. Reconciliation
// uses the saved submission record and never uploads the source again.
func Release(client *bz.Client, request Request) (bz.Object, error) {
	var data []byte
	var err error
	if !request.Reconcile && request.Action != "repair" {
		data, err = readSource(request.Source)
		if err != nil {
			return nil, err
		}
	}
	return withBot(client, request, func(target botTarget) (bz.Object, error) {
		if request.Reconcile {
			return reconcileBot(client, target, request)
		}
		if request.Action == "repair" {
			return repair(client, target, request)
		}
		var desc, lang, protocol, persistent any
		if request.Description != nil {
			desc = *request.Description
		}
		if request.Action == "create" {
			lang = request.Language
			protocol = request.Protocol
			persistent = request.Persistent
		}
		slot, err := opstate.NewPreview(
			target.path,
			target.accountID,
			request.Action,
			opstate.LocalPath(request.Source),
			desc,
			request.Public,
			lang,
			protocol,
			persistent,
		)
		if err != nil {
			return nil, err
		}
		if request.ApplyAccountID == "" {
			if err = slot.Begin(false); err != nil {
				return nil, err
			}
		}
		plan, err := releasePlan(client, target, request, data)
		if err != nil {
			return nil, err
		}
		if err = ops.CheckTarget(client, target.dir, plan, "", ""); err != nil {
			return nil, err
		}
		if plan["open_source"] == true && !request.Public {
			warning := "This Bot's source is public. Obtain separate approval for public release, then preview again with --public."
			if request.ApplyAccountID != "" {
				return nil, bz.Invalid(warning)
			}
			return plan.With(bz.Object{
				"dry_run":         true,
				"status":          "preview",
				"ready_to_submit": false,
				"warning":         warning,
			}), nil
		}
		if request.ApplyAccountID == "" {
			if err = slot.Save(plan, nil); err != nil {
				return nil, err
			}
			return plan.With(bz.Object{
				"dry_run":         true,
				"status":          "preview",
				"ready_to_submit": true,
			}), nil
		}
		previous, err := slot.Take("")
		if err != nil {
			return nil, err
		}
		if !previous.Equal(plan) {
			return nil, bz.Invalid("The source, target or settings have changed. Preview again.")
		}
		return submitRelease(client, target, plan, data)
	})
}

// submitRelease saves a pending record before uploading the approved source.
// A lost response leaves enough evidence to verify the release
// without sending the file again.
func submitRelease(client *bz.Client, target botTarget, plan bz.Object, data []byte) (bz.Object, error) {
	body, kind, err := submission(plan, data)
	if err != nil {
		return nil, err
	}
	if err = opstate.Invalidate(target.path); err != nil {
		return nil, err
	}
	target.state, err = opstate.SavePending(target.path, plan, bz.Object{
		"operation_id": "release-" + opstate.RandomKey(12),
		"status":       "pending",
		"phase":        "submit",
	})
	if err != nil {
		return nil, err
	}
	response, err := client.Exchange(bz.Request{
		Path:        "/mybots/create",
		Private:     true,
		Data:        body,
		ContentType: kind,
	})
	var reply bz.Object
	if err == nil {
		reply, err = bz.FormResult(response.Body)
	}
	if bz.ErrorCode(err) == "REJECTED" {
		if err := bz.RemoveFile(target.path); err != nil {
			return nil, err
		}
		return nil, err
	}
	if err == nil {
		target.state["acknowledged"] = true
		target.state.With(ops.Receipt(reply, plan))
		err = opstate.Persist(target.path, target.state)
	}
	if err != nil {
		return nil, target.uncertain(err, "submit")
	}
	// Force verification to fetch a fresh listing after the write.
	target.html = ""
	result, err := confirmRelease(client, target)
	if err != nil {
		return nil, err
	}
	return result.With(bz.Object{"has_warnings": bz.Truth(reply["warnings"])}), nil
}
