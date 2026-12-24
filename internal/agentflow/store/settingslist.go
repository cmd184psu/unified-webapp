package store

import "strings"

// SettingKind says how the page shows a setting.
type SettingKind string

const (
	KindNumber  SettingKind = "number"
	KindTime    SettingKind = "time" // a Go duration, such as 30m0s
	KindSwitch  SettingKind = "switch"
	KindChoice  SettingKind = "choice"
	KindText    SettingKind = "text"
	KindLong    SettingKind = "long"
	KindFolders SettingKind = "folders"
)

// SettingInfo describes one global setting for the "All settings" page (U10): what it is, in words the
// owner uses, and the value it has until it is changed. Values are text, the way they are stored.
type SettingInfo struct {
	Key     string      `json:"key"`
	Group   string      `json:"group"`
	Label   string      `json:"label"`
	Help    string      `json:"help"`
	Kind    SettingKind `json:"kind"`
	Default string      `json:"default"`
	Choices []string    `json:"choices,omitempty"`
}

const (
	groupWork     = "Writing and checking"
	groupRules    = "Rules for the code"
	groupPlan     = "Planning and the final check"
	groupTime     = "Time limits"
	groupAccounts = "Accounts and models"
	groupMac      = "This computer"
	groupSlices   = "Slices"
	groupPages    = "Pages"
	groupMessages = "Messages"
	groupHelper   = "Built-in coordinator"
)

var fixedSettings = []SettingInfo{
	{"max_attempts", groupWork, "Tries per task", "How many times a task may be tried before it is held. 2 to 50.", KindNumber, "5", nil},
	{"stuck_threshold", groupWork, "Same failure in a row", "After this many identical failures AF stops repeating and does something else. At most the tries per task.", KindNumber, "2", nil},
	{"max_infra_retries", groupWork, "Repeats after a fault outside the work", "A lost connection or a crashed model is not a failed try. This is how often it may happen in a row. 0 to 50.", KindNumber, "5", nil},
	{"auto_retry", groupWork, "Try another model after such a fault", "The next model of the role gets the task.", KindSwitch, "on", nil},
	{"review_panel", groupWork, "Reviews per task", "How many different models must each pass a task before it is merged. 1 to 3.", KindNumber, "1", nil},
	{"review_repair_limit", groupWork, "Repairs a review may ask for", "After this many, a task whose tests pass goes on and the last finding is kept as a follow-up. 0 never goes on.", KindNumber, "3", nil},
	{"risky_review_panel", groupWork, "Reviews for risky code", "How many model families must each pass a risky task.", KindNumber, "2", nil},
	{"auto_risk", groupWork, "Recognise risky code", "A task that touches one of the paths or words below counts as risky.", KindSwitch, "on", nil},
	{"risky_paths", groupWork, "Risky paths", "Separated by commas.", KindText, strings.Join(DefaultRiskyPaths, ", "), nil},
	{"risky_words", groupWork, "Risky words", "Separated by commas, looked for in a task's title and text.", KindText, strings.Join(DefaultRiskyWords, ", "), nil},

	{houseRulesKey, groupRules, "House rules", "Every writer and work reviewer gets the parts that fit its task. A heading starts a part: rules under \"Go\" only go to Go work.", KindLong, "", nil},
	{lintModeKey, groupRules, "Rule check by code", "off: not run. warn: findings are shown. enforce: findings fail the task.", KindChoice, LintWarn, []string{LintOff, LintWarn, LintEnforce}},
	{"rulings_file", groupRules, "Rulings file", "Where a project keeps its owner's rulings, inside the project.", KindText, "docs/rulings/RULINGS.md", nil},
	{"rulings_file_area_map", groupRules, "Areas of the rulings", "Which folders belong to which area, as JSON.", KindText, "{}", nil},

	{"plan_max_rounds", groupPlan, "Rounds of plan review", "How often a plan may go back to the planner. 1 to 50.", KindNumber, "5", nil},
	{"acceptance_rounds", groupPlan, "Rounds of final check", "How often gaps found in the finished work become new tasks. 0 leaves the check out.", KindNumber, "2", nil},
	{"auto_replan", groupPlan, "Ask once about a contradiction", "A contradiction that work finds in the requirements becomes one question to you.", KindSwitch, "off", nil},

	{"worker_timeout", groupTime, "Writing", "Longest time for one try at a task, such as 30m or 1h.", KindTime, "30m0s", nil},
	{"review_timeout", groupTime, "Work review", "", KindTime, "15m0s", nil},
	{"plan_timeout", groupTime, "Planning", "", KindTime, "30m0s", nil},
	{"verify_timeout", groupTime, "Checks", "", KindTime, "15m0s", nil},
	{"merger_timeout", groupTime, "Solving a merge clash", "", KindTime, "30m0s", nil},
	{"stall_minutes", groupTime, "Minutes of silence", "After this long without a sign of life, work counts as stalled. 0 turns this off.", KindNumber, "10", nil},

	{"backend_cooldown", groupAccounts, "Rest after no answer", "How long AF leaves a model alone that could not be reached, such as 2m.", KindTime, "2m0s", nil},
	{"seat_in_use_rest", groupAccounts, "Rest for a seat in use", "How long AF leaves a seat alone that someone else is using.", KindTime, "10m0s", nil},
	{"context_floor_tokens", groupAccounts, "Context of an unknown model", "How many tokens AF assumes a model can read when it does not say. 2048 or more.", KindNumber, "16384", nil},
	{"opencode_path", groupAccounts, "The opencode program", "A name or a full path.", KindText, "opencode", nil},

	{"verify_slots", groupMac, "Checks and merges at once", "1 to 64.", KindNumber, "2", nil},
	{"min_running_efforts", groupMac, "Builds to keep going", "AF starts agreed work by itself until this many builds run. 0: only what you start.", KindNumber, "0", nil},
	{"load_cap_tenths", groupMac, "Busiest AF may find it", "In tenths of the number of processors: 15 is one and a half times as many busy programs as processors. Above it AF starts nothing new.", KindNumber, "15", nil},
	{"min_free_mem_gb", groupMac, "Memory to leave free, in GB", "Below this AF starts nothing new.", KindNumber, "2", nil},
	{"min_free_space_gb", groupMac, "Disk space to leave free, in GB", "Below this AF starts nothing new and tells you.", KindNumber, "20", nil},
	{"stage_home_keep_days", groupMac, "Days to keep work folders", "0 deletes them as soon as they are done with.", KindNumber, "1", nil},
	{logKeepDaysKey, groupMac, "Days to keep logs", "0 keeps them for good.", KindNumber, "30", nil},
	{stageHomePressureKey, groupMac, "Make room when the disk fills up", "Old work folders go earlier when space is short.", KindSwitch, "on", nil},
	{newProjectBranchKey, groupMac, "Branch for finished work", "The finished work of a new project goes into this branch. AF makes it when it is missing. Merging it into main stays with you.", KindText, defaultNewProjectBranch, nil},
	{"cleanup_after_merge", groupMac, "Tidy up after a build", "A finished build's branches, work folders and records are removed once it is merged.", KindSwitch, "on", nil},
	{debugModeKey, groupMac, "Keep everything, to look for a fault", "Nothing is cleaned up while this is on. Turn it off again afterwards.", KindSwitch, "off", nil},
	{"browse_roots", groupMac, "Folders AF may browse", "The folder picker shows these and what is in them.", KindFolders, `["/"]`, nil},
	{copiesFolderKey, groupMac, "Folder for projects of other nodes", "When this computer builds for another node, it keeps a copy of the project here.", KindText, defaultCopiesFolder, nil},
	{"api_read_timeout_ms", groupMac, "Longest wait for a page's data", "In thousandths of a second. 0 waits for ever.", KindNumber, "5000", nil},
	{"api_slow_log_ms", groupMac, "When an answer counts as slow", "In thousandths of a second. Slow ones are written to the log. 0 turns this off.", KindNumber, "2000", nil},

	{jobNodeLimitKey, groupSlices, "Slices at once", "", KindNumber, "4", nil},
	{jobPerAccountLimitKey, groupSlices, "Slices at once on one account", "", KindNumber, "4", nil},
	{jobBuildLimitKey, groupSlices, "Checks of slices at once", "", KindNumber, "2", nil},

	{buildViewKey, groupPages, "First view of a build", "A browser keeps the view you last picked. This is what it shows before that.", KindChoice, buildViews[0], buildViews},

	{"notify_macos", groupMessages, "Show a message on this Mac", "When something needs you.", KindSwitch, "on", nil},
	{"notify_command", groupMessages, "Run a command", "It gets the message as its only argument. Empty: none.", KindText, "", nil},
	{"notify_url", groupMessages, "Send to an address", "The message is posted there as JSON. Empty: none.", KindText, "", nil},
	{"botchat_url", groupMessages, "BotChat address", "Such as https://botchat.example.net. Empty turns BotChat off.", KindText, "", nil},
	{"botchat_mode", groupMessages, "Work through BotChat", "mirror: AF does the work itself and only tells BotChat what happens. dispatch: each step is also handed out through BotChat.", KindChoice, "mirror", []string{"mirror", "dispatch"}},
	{"botchat_key_file", groupMessages, "BotChat key file", "The file that holds the key. It is read for every message.", KindText, "", nil},

	{"coordinator_check_minutes", groupHelper, "Minutes between its checks", "0 turns it off.", KindNumber, "60", nil},
	{"coordinator_runs_per_day", groupHelper, "Runs per day", "0 is no limit.", KindNumber, "24", nil},
	{"coordinator_timeout", groupHelper, "Longest time for a run", "", KindTime, "30m0s", nil},
	{"coordinator_actions_per_run", groupHelper, "Actions per run", "More than this are left out and logged.", KindNumber, "20", nil},
	{"coordinator_runbook", groupHelper, "Its instructions", "The file it follows.", KindText, "~/work/coordinator/BEAM-COORD.md", nil},
}

// SettingsList is every setting the owner may change on the "All settings" page, in the order it shows them.
func SettingsList() []SettingInfo {
	out := append([]SettingInfo{}, fixedSettings...)
	for _, t := range Tunables {
		out = append(out, t.info())
	}
	return out
}

// listedSetting says whether a key is on that page.
func listedSetting(key string) bool {
	for _, info := range SettingsList() {
		if info.Key == key {
			return true
		}
	}
	return false
}
