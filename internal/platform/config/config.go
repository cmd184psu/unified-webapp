package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	botchatconfig "cmd184psu/unified-webapp/internal/botchat/config"
)

const DefaultConfigPath = "~/.unified-webapp.json"

// Config is the top-level unified server configuration.
type Config struct {
	Port         int                  `json:"port"`
	TLSCert      string               `json:"tls_cert"`
	TLSKey       string               `json:"tls_key"`
	Routing      map[string]string    `json:"host_routing"` // hostname → module name
	Server       ServerConfig         `json:"server"`
	Grocery      GroceryConfig        `json:"grocery"`
	Todo         TodoConfig           `json:"todo"`
	Slideshow    SlideshowConfig      `json:"slideshow"`
	Menuserver   MenuserverConfig     `json:"menuserver"`
	Obsidianoid  ObsidianoidConfig    `json:"obsidianoid"`
	Multissh     MultisshConfig       `json:"multissh"`
	Certmachine  CertmachineConfig    `json:"certmachine"`
	Taskmaster   TaskmasterConfig     `json:"taskmaster"`
	Utuber       UtuberConfig         `json:"utuber"`
	Auth         AuthConfig           `json:"auth"`
	Admin        AdminConfig          `json:"admin"`
	Smbedit      SmbeditConfig        `json:"smbedit"`
	IssueTracker IssueTrackerConfig   `json:"issuetracker"`
	Timetracker  TimetrackerConfig    `json:"timetracker"`
	Sampler      SamplerConfig        `json:"sampler"`
	Haproxy      HaproxyConfig        `json:"haproxy"`
	Agentflow    AgentflowConfig      `json:"agentflow"`
	Termsvc      TermsvcConfig        `json:"termsvc"`
	Botchat      botchatconfig.Config `json:"botchat"`

	// configPath is the absolute path Load read this Config from (empty when
	// built via DefaultConfig()/WriteDefault without going through Load, or
	// when the config file did not exist). It is unexported (json:"-" is
	// redundant for an unexported field, but not serialized regardless) so
	// admin's live-apply (T5.3) can locate the file to splice without every
	// caller threading a path around separately.
	configPath string
}

// ConfigPath returns the absolute path this Config was loaded from (see
// Load), or "" if it was never loaded from a file.
func (c *Config) ConfigPath() string {
	return c.configPath
}

// AuthConfig holds the shared authentication/authorization configuration
// surface used across modules. Modules maps a module name (or the reserved
// "admin" pseudo-module) to its two-state auth config: present (even as `{}`)
// means protected, absent means open. See ModuleAuthConfig.
type AuthConfig struct {
	Modules      map[string]ModuleAuthConfig `json:"modules"`
	AdminPIN     string                      `json:"admin_pin"`
	AdminPINFile string                      `json:"admin_pin_file"`
	DataDir      string                      `json:"data_dir"`
	CookieSecure bool                        `json:"cookie_secure"`
	CookieDomain string                      `json:"cookie_domain"`
	Session      SessionConfig               `json:"session"`
	LDAP         LDAPConfig                  `json:"ldap"`
	// PINs is a tombstone for the removed auth.pins (identity PIN table).
	// It is never populated by config we write ourselves -- it exists only
	// to detect the legacy key at decode time (see Load) and to remain
	// marshal-invisible (json:"...,omitempty" on a nil RawMessage) so the
	// admin live-apply path never re-writes a "pins": null that would brick
	// the next boot on this very check.
	PINs    json.RawMessage `json:"pins,omitempty"`
	APIKeys []NamedHash     `json:"api_keys"`
	Passkey PasskeyConfig   `json:"passkey"`
}

// ModuleAuthConfig is the per-module auth configuration. A module present in
// AuthConfig.Modules (even as an empty `{}`) is protected; PinFile, when
// non-empty, offers a per-module door-code PIN alongside LDAP/passkey.
type ModuleAuthConfig struct {
	PinFile string `json:"pin_file"`
	// IdleMinutes signs a session out of this module after that long
	// without real use (0 = the default, 60). See MaxIdleMinutes.
	IdleMinutes int `json:"idle_minutes,omitempty"`
}

// DefaultIdleMinutes and MaxIdleMinutes bound auth.modules.<m>.idle_minutes.
const (
	DefaultIdleMinutes = 60
	MaxIdleMinutes     = 7 * 24 * 60
)

// legacyModuleAuthError is returned when a module's auth.modules entry is a
// legacy JSON array (the old accepted-methods list) rather than an object.
const legacyModuleAuthErrFmt = "per-module method lists were removed; use {} (protected) or {\"pin_file\": \"./todo.pin\"} — see Authentication in README.md"

// UnmarshalJSON detects the legacy per-module accepted-methods array
// (`["ldap", "pin"]`) and fails with a targeted migration error instead of
// silently misinterpreting it. moduleAuthConfigsUnmarshal (used by
// AuthConfig's decode path) additionally prefixes this error with the
// module's key so the operator knows exactly which entry to fix.
func (m *ModuleAuthConfig) UnmarshalJSON(data []byte) error {
	trimmed := bytesTrimLeftSpace(data)
	if len(trimmed) > 0 && trimmed[0] == '[' {
		return fmt.Errorf("%s", legacyModuleAuthErrFmt)
	}
	type alias ModuleAuthConfig
	var a alias
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	*m = ModuleAuthConfig(a)
	return nil
}

// bytesTrimLeftSpace trims leading JSON whitespace without importing
// encoding/json's internal helpers or bytes just for this one use.
func bytesTrimLeftSpace(b []byte) []byte {
	i := 0
	for i < len(b) {
		switch b[i] {
		case ' ', '\t', '\r', '\n':
			i++
			continue
		}
		break
	}
	return b[i:]
}

// authConfigRemovedPINsErr is the fatal boot error for the legacy top-level
// auth.pins key (the removed identity-PIN table). A literal `"pins": null`
// also decodes to a non-empty json.RawMessage (the 4 bytes "null") and
// therefore fires this error too -- deliberate (see PLAN-auth-two-state.md
// S1): null only appears when something wrote the legacy key, and failing
// loud names the fix.
const authConfigRemovedPINsErr = "auth.pins was removed; identity comes from LDAP, door codes are per-module pin_file"

// UnmarshalJSON decodes AuthConfig with two hard-break checks beyond plain
// field decoding:
//
//  1. auth.modules is decoded key-by-key so a legacy accepted-methods-array
//     value produces an error naming the offending module
//     ("auth.modules.<key>: ...").
//  2. the legacy auth.pins key (detected via the PINs json.RawMessage
//     tombstone) fails the whole load with authConfigRemovedPINsErr.
func (a *AuthConfig) UnmarshalJSON(data []byte) error {
	type alias AuthConfig
	shadow := struct {
		Modules json.RawMessage `json:"modules"`
		*alias
	}{
		alias: (*alias)(a),
	}
	if err := json.Unmarshal(data, &shadow); err != nil {
		return err
	}

	if len(shadow.Modules) > 0 {
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(shadow.Modules, &raw); err != nil {
			return fmt.Errorf("auth.modules: %w", err)
		}
		modules := make(map[string]ModuleAuthConfig, len(raw))
		for key, v := range raw {
			var m ModuleAuthConfig
			if err := json.Unmarshal(v, &m); err != nil {
				return fmt.Errorf("auth.modules.%s: %w", key, err)
			}
			modules[key] = m
		}
		a.Modules = modules
	}

	if len(a.PINs) > 0 {
		return fmt.Errorf("%s", authConfigRemovedPINsErr)
	}

	return nil
}

// SessionConfig controls session lifetime and sliding-refresh behavior.
type SessionConfig struct {
	// TTLHours is the maximum session length: sign in again after this long
	// even while active (default 720 = 30d, 0 = default). Idle sign-out is
	// per module (ModuleAuthConfig.IdleMinutes).
	TTLHours int `json:"ttl_hours"`
	// RefreshAfterFraction is no longer used (sessions renew on real use,
	// per module); kept so existing configs still load.
	RefreshAfterFraction float64 `json:"refresh_after_fraction,omitempty"`
}

// NamedHash pairs an operator-facing name with a stored credential hash.
// Hash is bcrypt for pins, "sha256:<hex>" for api keys.
type NamedHash struct {
	Purpose string `json:"purpose,omitempty"`
	Name    string `json:"name"`
	Hash    string `json:"hash"`
	// Modules is where an API key works: module names, or "*" for every
	// protected module. An empty list (a legacy key) means "*". Unused by pins.
	Modules []string `json:"modules,omitempty"`
}

const (
	APIKeyOperator      = "operator"
	APIKeyPeerTransport = "peer-transport"
)

// EffectiveKeyPurpose handles old mirrors, whose only distinguishing metadata
// was the peer: name prefix. Explicit operator metadata keeps a verified manual
// key with that name usable under its existing module scopes.
func EffectiveKeyPurpose(name, purpose string) string {
	if purpose != "" {
		return purpose
	}
	if strings.HasPrefix(name, "peer:") || strings.HasPrefix(name, "peer-transport:") {
		return APIKeyPeerTransport
	}
	return APIKeyOperator
}

// AllModules is the Modules value meaning "every protected module".
const AllModules = "*"

// AgentflowHostGrantScope limits an API key to Agentflow's owner-grant endpoint.
const AgentflowHostGrantScope = "agentflow:host-grant"

// LDAPConfig configures LDAP authentication. Full behavior is ported in
// T3.7; fields are defined now for validation.
type LDAPConfig struct {
	URL            string   `json:"url"`
	StartTLS       bool     `json:"start_tls"`
	InsecureTLS    bool     `json:"insecure_tls"`
	BindDN         string   `json:"bind_dn"`
	BindPassword   string   `json:"bind_password"`
	BaseDN         string   `json:"base_dn"`
	UserFilter     string   `json:"user_filter"`
	RequiredGroups []string `json:"required_groups"`
	TimeoutSeconds int      `json:"timeout_seconds"`
}

// PasskeyConfig configures WebAuthn/passkey authentication.
type PasskeyConfig struct {
	RPID string `json:"rp_id"`
	// RPOrigins are extra allowed origins. Every routed host under RPID is
	// allowed automatically (see auth.PasskeyOrigins).
	RPOrigins []string `json:"rp_origins"`
	// Hosts are the routed host names, filled in at boot and on a live apply.
	// Never persisted.
	Hosts []string `json:"-"`
}

// ServerConfig holds configuration for the shared HTTP server infrastructure,
// as opposed to any single module.
type ServerConfig struct {
	// OriginCheck controls request-origin validation. Semantics are wired up
	// separately; this field only carries the configured value for now.
	OriginCheck string `json:"origin_check"`
	// SSEMaxSubscribers caps concurrent SSE subscribers per broker across all
	// modules. 0 (unset) takes DefaultSSEMaxSubscribers.
	SSEMaxSubscribers int `json:"sse_max_subscribers"`
	// SharedStaticDir is the directory holding the shared asset tree served at
	// /shared/ on every module host. Empty disables the mount.
	SharedStaticDir string `json:"shared_static_dir"`
}

// DefaultSSEMaxSubscribers is the SSE subscriber cap applied when
// server.sse_max_subscribers is unset (0) in the config file.
const DefaultSSEMaxSubscribers = 64

// ObsidianoidVault holds the per-vault configuration for the obsidianoid module.
type ObsidianoidVault struct {
	Path  string `json:"path"`
	Name  string `json:"name"`
	Theme string `json:"theme"`
}

// ObsidianoidConfig holds configuration specific to the obsidianoid module.
type ObsidianoidConfig struct {
	StaticDir        string             `json:"static_dir"`
	DataDir          string             `json:"data_dir"`
	Vaults           []ObsidianoidVault `json:"vaults"`
	ThreadsFolder    string             `json:"threads_folder"`
	ThreadCount      int                `json:"thread_count"`
	AutoSaveDisabled bool               `json:"autosave_disabled"`
	// SSEMaxSubscribers is the effective SSE subscriber cap, copied from
	// Config.Server.SSEMaxSubscribers by Load. Not read from the config file.
	SSEMaxSubscribers int `json:"-"`
}

// TodoConfig holds configuration specific to the todo module.
type TodoConfig struct {
	StaticDir           string `json:"static_dir"`
	DataDir             string `json:"data_dir"`
	Ext                 string `json:"ext"`
	DefaultSubject      string `json:"default_subject"`
	SyncIntervalSeconds int    `json:"sync_interval_seconds"`
	// SSEMaxSubscribers is the effective SSE subscriber cap, copied from
	// Config.Server.SSEMaxSubscribers by Load. Not read from the config file.
	SSEMaxSubscribers int `json:"-"`
}

// AdminConfig holds configuration specific to the admin module (FR-M). Admin
// is always protected (T3.1's boot validation refuses it routed without
// exactly one operator-PIN form), so it carries no other module's data
// fields yet -- T5.1 is a static-shell scaffold only.
type AdminConfig struct {
	StaticDir    string `json:"static_dir"`
	MaxBodyBytes int64  `json:"max_body_bytes"`
}

// MenuserverConfig holds configuration specific to the menuserver module.
type MenuserverConfig struct {
	StaticDir    string `json:"static_dir"`
	DataDir      string `json:"data_dir"`
	ShowAllPages bool   `json:"show_all_pages"`
}

// TimetrackerConfig holds configuration specific to the timetracker module.
type TimetrackerConfig struct {
	StaticDir string `json:"static_dir"` // e.g. ./web/timetracker
	DataFile  string `json:"data_file"`  // e.g. ./data/timetracker.json
	// ReportDB is the SQLite file holding per-customer per-day reports.
	// Empty means "timetracker-reports.db" next to DataFile.
	ReportDB string `json:"report_db"`
}

// SamplerConfig holds configuration specific to the sampler module -- the
// shared-theme/shared-component demo page (FR-10).
type SamplerConfig struct {
	StaticDir string `json:"static_dir"` // e.g. ./web/sampler
	// SharedStaticDir is the effective shared-asset directory, copied from
	// Config.Server.SharedStaticDir by applyServerDefaults, mirroring the
	// SSEMaxSubscribers copy-down pattern. Not read from the config file --
	// sampler's build.go demonstrates the per-module static.MountShared path
	// against this value (docs/adding-a-module.md).
	SharedStaticDir string `json:"-"`
}

// MusicConfig holds music configuration. Collections are discovered automatically
// by scanning subdirectories of AudioDir; no explicit list is needed.
type MusicConfig struct {
	AudioDir string `json:"audio_dir"`
}

// SlideshowConfig holds configuration specific to the slideshow module.
type SlideshowConfig struct {
	StaticDir       string      `json:"static_dir"`
	ImageDir        string      `json:"image_dir"`
	Prefix          string      `json:"prefix"`
	DefaultSubject  string      `json:"default_subject"`
	IntervalSeconds int         `json:"interval_seconds"`
	AgeCutoffDays   int         `json:"age_cutoff_days"`
	DefaultMode     string      `json:"default_mode"`
	DefaultShuffle  bool        `json:"default_shuffle"`
	DefaultTheme    string      `json:"default_theme"`
	Music           MusicConfig `json:"music"`
	// SSEMaxSubscribers is the effective SSE subscriber cap, copied from
	// Config.Server.SSEMaxSubscribers by Load. Not read from the config file.
	SSEMaxSubscribers int `json:"-"`
}

// GroceryConfig holds configuration specific to the grocery module.
type GroceryConfig struct {
	StaticDir           string   `json:"static_dir"`
	DataFile            string   `json:"data_file"`
	Groups              []string `json:"groups"`
	Progress            bool     `json:"progress"`
	SyncIntervalSeconds int      `json:"sync_interval_seconds"`
	Title               string   `json:"title"`
	// SSEMaxSubscribers is the effective SSE subscriber cap, copied from
	// Config.Server.SSEMaxSubscribers by Load. Not read from the config file.
	SSEMaxSubscribers int `json:"-"`
}

// MultisshConfig holds configuration specific to the multissh module.
//
// StrictHostKey controls SSH host-key verification. When false (the default,
// suited to trusted lab networks with frequently rebuilt VMs) SSH connections
// skip host-key verification. When true, host keys are verified against
// KnownHostsPath for both the terminal bridge and SFTP broadcasts, failing
// closed if that file is missing or a key is unknown/mismatched.
//
// SSHDir, UploadDir, BrowseRoot and KnownHostsPath are resolved at Build time
// when left empty, so the written default config keeps them as present-but-empty
// strings rather than baking machine-specific paths into the file.
type MultisshConfig struct {
	StaticDir      string `json:"static_dir"`
	SSHDir         string `json:"ssh_dir"`
	UploadDir      string `json:"upload_dir"`
	HostsPath      string `json:"hosts_path"`
	BrowseRoot     string `json:"browse_root"`
	MaxSessions    int    `json:"max_sessions"`
	MaxUploadBytes int64  `json:"max_upload_bytes"`
	StrictHostKey  bool   `json:"strict_host_key"`
	KnownHostsPath string `json:"known_hosts_path"`
}

// CertmachineConfig holds configuration specific to the certmachine module.
//
// StaticDir, DBPath and LegacyImportDir all accept a leading ~ (expanded at
// Load time). LegacyImportDir left empty means no legacy PKI import is
// attempted; DefaultValidityDays and ExpiryWarnDays of 0 take their FR-1
// defaults, validated once by normalizeCertmachine.
//
// TrustDeviceEnabled gates the "Trust this CA on this device" button
// (POST /api/ca/trust, internal/certmachine/trust.go): when false (the
// default) the route refuses with 409 and the button stays out of the UI.
// It defaults to false because turning it on means this process will run
// sudo -- platform trust-store commands against the host it runs on,
// whenever the button is clicked, with no per-click confirmation beyond
// whatever the operator's sudoers NOPASSWD entry already grants. See the
// README's "Automatic device trust" section before setting this true.
type CertmachineConfig struct {
	StaticDir           string `json:"static_dir"`
	DBPath              string `json:"db_path"`
	LegacyImportDir     string `json:"legacy_import_dir"`
	DefaultValidityDays int    `json:"default_validity_days"`
	ExpiryWarnDays      int    `json:"expiry_warn_days"`
	TrustDeviceEnabled  bool   `json:"trust_device_enabled"`
}

// IssueTrackerConfig holds configuration specific to the issuetracker module.
// DefaultUser names the users row that owns reporter/assignee attribution when
// a request carries no authenticated principal (open mode); it is a data row,
// not a credential. Module auth is a platform concern (auth.modules).
type IssueTrackerConfig struct {
	StaticDir   string                  `json:"static_dir"`
	DBPath      string                  `json:"db_path"`
	DefaultUser IssueTrackerDefaultUser `json:"default_user"`
}

// IssueTrackerDefaultUser is the open-mode fallback user. Email is used as the
// stable username key; Name is the display name.
type IssueTrackerDefaultUser struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

// Termsvc defaults (FR-7).
const (
	DefaultTermsvcMaxSessions = 64
	DefaultRingBytes          = 256 << 10 // 256 KiB
)

// TermsvcConfig holds configuration specific to the termsvc module.
type TermsvcConfig struct {
	StaticDir   string `json:"static_dir"`
	SocketPath  string `json:"socket_path"`
	DataDir     string `json:"data_dir"`
	HomesRoot   string `json:"homes_root"`
	MaxSessions int    `json:"max_sessions"`
	RingBytes   int64  `json:"ring_bytes"`
}

// Certmachine defaults (FR-1).
const (
	DefaultCertValidityDays = 365
	DefaultExpiryWarnDays   = 30
)

// SmbeditConfig holds configuration specific to the smbedit module.
//
// DataDir is where the module persists its state file (state.json); it is
// created at Build time if missing. PickerRoot is the directory whose
// subdirectories the share-path folder picker lists; empty means /opt.
type SmbeditConfig struct {
	StaticDir  string `json:"static_dir"`
	DataDir    string `json:"data_dir"`
	PickerRoot string `json:"picker_root"`
}

// Haproxy module defaults applied by Load when the operator leaves a field at
// its zero value. The per-OS path defaults (config_path, certs_dir, …) are not
// here: they come from the OS driver at Build time (FRD §9, "Every default
// comes from the driver"), because they differ by platform.
const (
	// DefaultHaproxyBackupKeep is how many timestamped backups of the live
	// config and crt-list the module keeps when backup_keep is unset.
	DefaultHaproxyBackupKeep = 10
	// DefaultHaproxyExpiryWarnDays is the window within which a cert counts as
	// "soon to expire" when expiry_warn_days is unset.
	DefaultHaproxyExpiryWarnDays = DefaultExpiryWarnDays
)

// HaproxyCertMachineConfig holds the editor's connection to its CertMachine
// service: the base URL, an API key (sent as a Bearer token), and an optional
// CA file to trust. CertMachine is the sole source of certs (D10, D15).
type HaproxyCertMachineConfig struct {
	URL    string `json:"url"`
	APIKey string `json:"api_key"`
	CAFile string `json:"ca_file"`
}

// String renders the CertMachine config with the API key redacted to "(set)"
// (or "" when unset), so the secret never reaches a log line even when the
// whole HaproxyConfig is formatted with %v/%s. This mirrors how the admin
// module redacts the LDAP bind_password (internal/admin/handler.go). fmt
// applies this Stringer to the field when formatting the parent struct.
func (c HaproxyCertMachineConfig) String() string {
	key := ""
	if c.APIKey != "" {
		key = "(set)"
	}
	return fmt.Sprintf("{URL:%s APIKey:%s CAFile:%s}", c.URL, key, c.CAFile)
}

// HaproxyConfig holds configuration specific to the haproxy editor module.
//
// StaticDir and DataDir follow the smbedit pattern: DataDir is where state.json
// and certs.json live (created at Build time). OS selects the platform driver
// ("auto" detects it). The remaining path fields override the driver's per-OS
// defaults; left empty, the driver supplies them. CertMachine is the remote
// cert source. The api_key inside CertMachine is a secret: it is redacted in
// every config/status view and never logged (see HaproxyCertMachineConfig).
type HaproxyConfig struct {
	StaticDir       string                   `json:"static_dir"`
	DataDir         string                   `json:"data_dir"`
	OS              string                   `json:"os"`
	ConfigPath      string                   `json:"config_path"`
	CertsDir        string                   `json:"certs_dir"`
	CrtListPath     string                   `json:"crt_list_path"`
	StatsSocketPath string                   `json:"stats_socket_path"`
	BackupDir       string                   `json:"backup_dir"`
	ServiceName     string                   `json:"service_name"`
	BackupKeep      int                      `json:"backup_keep"`
	ExpiryWarnDays  int                      `json:"expiry_warn_days"`
	CertMachine     HaproxyCertMachineConfig `json:"certmachine"`

	// SSEMaxSubscribers is the effective SSE subscriber cap, copied from
	// Config.Server.SSEMaxSubscribers by Load. Not read from the config file.
	SSEMaxSubscribers int `json:"-"`
}

// Multissh session-count bounds. MaxSessions is validated in exactly one place
// (Load); Build trusts the resolved value and performs no re-validation.
const (
	DefaultMaxSessions = 10
	MaxMaxSessions     = 10
)

// TaskmasterLane seeds one lane into the taskmaster DB at startup.
type TaskmasterLane struct {
	Name  string `json:"name"`
	Width int    `json:"width"`
}

// TaskmasterConfig holds configuration specific to the taskmaster module.
type TaskmasterConfig struct {
	StaticDir string           `json:"static_dir"`
	DBPath    string           `json:"db_path"`
	Lanes     []TaskmasterLane `json:"lanes"`
	AllowSudo bool             `json:"allow_sudo"` // default false; see FRD §8
	// SSEMaxSubscribers is the effective SSE subscriber cap, copied from
	// Config.Server.SSEMaxSubscribers by Load. Not read from the config file.
	SSEMaxSubscribers int `json:"-"`
	// ProgressIntervalMs is the func-task progress persistence/board-event
	// throttle (plan Q3/§4.8): taskmaster.Open uses it as given when > 0
	// (falling back to a 2000ms default otherwise). Load normalizes and
	// clamps it via normalizeTaskmaster to
	// [MinTaskmasterProgressIntervalMs, MaxTaskmasterProgressIntervalMs],
	// defaulting a zero value to DefaultTaskmasterProgressIntervalMs, so the
	// 2s floor (owner decision, FRD Q3) can never be configured away.
	ProgressIntervalMs int `json:"progress_interval_ms"`
}

// Taskmaster progress-interval bounds (plan Q3/§4.8). Default equals Max: the
// floor is "never slower than today's 2000ms cadence", so the default and the
// ceiling are the same value; only the minimum (a faster, still-safe cadence)
// differs.
const (
	DefaultTaskmasterProgressIntervalMs = 2000
	MinTaskmasterProgressIntervalMs     = 100
	MaxTaskmasterProgressIntervalMs     = 2000
)

// UtuberConfig holds configuration specific to the utuber module.
//
// PythonBin is the Python interpreter used by the yt-dlp self-update
// endpoint. It is a config-level default only: a value saved through the
// module's UI settings menu overrides it at runtime. It is passed as argv[0]
// to the executor, never through a shell.
//
// CookiesFile names the Netscape-format cookie jar yt-dlp uses to
// authenticate age-restricted downloads (D5 Fix 2). Empty means "let utuber
// pick a default location that is a sibling of download_dir, deliberately
// NOT inside it" -- a cookie is a real credential, and /downloads/ serves
// download_dir unauthenticated. Either way, the flag is only ever passed to
// yt-dlp when the resolved file actually exists on disk, so an unconfigured
// or deleted jar degrades to today's cookie-less behavior rather than an
// error.
type UtuberConfig struct {
	StaticDir   string `json:"static_dir"`
	DownloadDir string `json:"download_dir"`
	Workers     int    `json:"workers"`
	PythonBin   string `json:"python_bin"`
	CookiesFile string `json:"cookies_file"`
}

// Utuber worker-count bounds and interpreter default. Workers is validated in
// exactly one place (Load); utuber.Build trusts the resolved value and
// performs no re-validation.
const (
	DefaultUtuberWorkers   = 1
	MaxUtuberWorkers       = 8
	DefaultUtuberPythonBin = "python3.12"
)

// AgentflowConfig holds configuration specific to the agentflow module.
// Everything else (backends, models, limits, projects) lives in the module's
// own database under DataDir.
type AgentflowConfig struct {
	StaticDir                      string                         `json:"static_dir"`
	DataDir                        string                         `json:"data_dir"`
	SSEMaxSubscribers              int                            `json:"-"`
	MemoryPerCommandGB             int                            `json:"memory_per_command_gb"`
	ConfigPath                     string                         `json:"-"`
	UnconfinedVerificationOwner    string                         `json:"unconfined_verification_owner,omitempty"`
	UnconfinedVerificationProfiles []AgentflowVerificationProfile `json:"unconfined_verification_profiles,omitempty"`
}

// AgentflowVerificationProfile grants an exact host command to one task.
// Only the server configuration can define a profile.
type AgentflowVerificationProfile struct {
	Name           string   `json:"name"`
	Project        string   `json:"project"`
	Effort         int64    `json:"effort"`
	Task           string   `json:"task"`
	Executable     string   `json:"executable"`
	SHA256         string   `json:"sha256"`
	Args           []string `json:"args"`
	Directory      string   `json:"directory"`
	TimeoutSec     int      `json:"timeout_seconds"`
	CodeProvenance string   `json:"code_provenance"`
	JSONOutput     string   `json:"json_output,omitempty"`
	TaskInputs     []string `json:"task_inputs,omitempty"`
}

// DefaultConfig returns a Config populated with safe defaults.
func DefaultConfig() *Config {
	return &Config{
		Port:    8080,
		Routing: map[string]string{},
		Grocery: GroceryConfig{
			StaticDir:           "./web/grocery",
			DataFile:            "./data/grocery.json",
			SyncIntervalSeconds: 1,
			Title:               "Grocery List",
			Groups: []string{
				"Produce",
				"Meats",
				"mid store",
				"back wall",
				"frozen",
				"deli area near front",
			},
		},
		Todo: TodoConfig{
			StaticDir:           "./web/todo",
			DataDir:             "./data/todo",
			Ext:                 "json",
			DefaultSubject:      "home",
			SyncIntervalSeconds: 1,
		},
		Slideshow: SlideshowConfig{
			StaticDir:       "./web/slideshow",
			ImageDir:        "./data/slideshow",
			Prefix:          "slides",
			IntervalSeconds: 8,
			DefaultMode:     "kenburns",
			DefaultTheme:    "dark",
		},
		Menuserver: MenuserverConfig{
			StaticDir: "./web/menuserver",
			DataDir:   "./data/menuserver",
		},
		Timetracker: TimetrackerConfig{
			StaticDir: "./web/timetracker",
			DataFile:  "./data/timetracker.json",
		},
		Sampler: SamplerConfig{
			StaticDir: "./web/sampler",
		},
		Obsidianoid: ObsidianoidConfig{
			StaticDir:     "./web/obsidianoid",
			DataDir:       "./data/obsidianoid",
			ThreadsFolder: "Threads",
			ThreadCount:   4,
		},
		Multissh: MultisshConfig{
			StaticDir:      "./web/multissh",
			HostsPath:      "./data/multissh/multissh-hosts.json",
			MaxSessions:    DefaultMaxSessions,
			MaxUploadBytes: 8 << 30, // 8 GiB
			StrictHostKey:  false,
		},
		Taskmaster: TaskmasterConfig{
			StaticDir:          "./web/taskmaster",
			DBPath:             "./data/taskmaster/taskmaster.db",
			Lanes:              []TaskmasterLane{},
			AllowSudo:          false,
			ProgressIntervalMs: DefaultTaskmasterProgressIntervalMs,
		},
		Certmachine: CertmachineConfig{
			StaticDir:           "./web/certmachine",
			DBPath:              "./data/certmachine/certmachine.db",
			LegacyImportDir:     "",
			DefaultValidityDays: DefaultCertValidityDays,
			ExpiryWarnDays:      DefaultExpiryWarnDays,
		},
		Utuber: UtuberConfig{
			StaticDir:   "./web/utuber",
			DownloadDir: "./data/utuber/downloads",
			Workers:     DefaultUtuberWorkers,
			PythonBin:   DefaultUtuberPythonBin,
		},
		Admin: AdminConfig{
			StaticDir:    "./web/admin",
			MaxBodyBytes: defaultModuleBodyBytes,
		},
		Auth: AuthConfig{
			// Present-but-empty (FR-A14): a config with no operator edits to
			// this section loads identically to a config with no "auth" key
			// at all -- ValidatePolicy's fast path and FromConfig's lazy key
			// creation both key off len()/=="" checks, which empty
			// maps/slices satisfy exactly like nil. Written out explicitly
			// (rather than left as Go's zero value, which would marshal
			// Modules/APIKeys as JSON null) so an operator opening the
			// generated file sees the auth surface's shape instead of an
			// unexplained null. PINs is deliberately left at its zero value
			// (nil json.RawMessage) -- it is a marshal-invisible tombstone
			// for the removed auth.pins key (json:"pins,omitempty"), and
			// must never be written back out.
			Modules: map[string]ModuleAuthConfig{},
			APIKeys: []NamedHash{},
		},
		Smbedit: SmbeditConfig{
			StaticDir:  "./web/smbedit",
			DataDir:    "./data/smbedit",
			PickerRoot: "/opt",
		},
		Haproxy: HaproxyConfig{
			StaticDir:      "./web/haproxy",
			DataDir:        "./data/haproxy",
			OS:             "auto",
			BackupKeep:     DefaultHaproxyBackupKeep,
			ExpiryWarnDays: DefaultHaproxyExpiryWarnDays,
		},
		Agentflow: AgentflowConfig{
			StaticDir:          "./web/agentflow",
			DataDir:            "./data/agentflow",
			SSEMaxSubscribers:  DefaultSSEMaxSubscribers,
			MemoryPerCommandGB: 6,
		},
		Termsvc: TermsvcConfig{
			StaticDir:   "./web/termsvc",
			DataDir:     "./data/termsvc",
			MaxSessions: DefaultTermsvcMaxSessions,
			RingBytes:   DefaultRingBytes,
		},
		Botchat: botchatconfig.Config{
			DataDir: "/opt/unified-webapp/data/botchat",
			Chat:    botchatconfig.ChatConfig{MessageRetentionDays: 7},
		},
		IssueTracker: IssueTrackerConfig{
			StaticDir: "./web/issuetracker",
			DBPath:    "./data/issuetracker/issues.db",
			DefaultUser: IssueTrackerDefaultUser{
				Name:  "Unassigned",
				Email: "unassigned@localhost",
			},
		},
		Server: ServerConfig{
			OriginCheck:       "enforce",
			SSEMaxSubscribers: DefaultSSEMaxSubscribers,
		},
	}
}

// defaultModuleBodyBytes is the request-body ceiling applied to a module
// config's MaxBodyBytes when left unset (0), mirroring
// cmd/server/main.go's defaultBodyLimit convention.
const defaultModuleBodyBytes int64 = 1 << 20 // 1 MiB

// ExpandPath expands a leading ~ to the user home directory.
func ExpandPath(path string) (string, error) {
	if len(path) == 0 || path[0] != '~' {
		return path, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("could not determine home directory: %w", err)
	}
	return filepath.Join(home, path[1:]), nil
}

// Load reads the config file at path (~ supported). Missing file returns defaults.
func Load(path string) (*Config, error) {
	expanded, err := ExpandPath(path)
	if err != nil {
		return nil, err
	}

	cfg := DefaultConfig()
	cfg.configPath = expanded

	data, err := os.ReadFile(expanded)
	if os.IsNotExist(err) {
		applyServerDefaults(cfg)
		return cfg, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading config %s: %w", expanded, err)
	}
	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parsing config %s: %w", expanded, err)
	}

	if err := expandGroceryPaths(&cfg.Grocery); err != nil {
		return nil, err
	}
	if err := expandTodoPaths(&cfg.Todo); err != nil {
		return nil, err
	}
	if err := expandSlideshowPaths(&cfg.Slideshow); err != nil {
		return nil, err
	}
	if err := expandMenuserverPaths(&cfg.Menuserver); err != nil {
		return nil, err
	}
	if err := expandTimetrackerPaths(&cfg.Timetracker); err != nil {
		return nil, err
	}
	if err := expandSamplerPaths(&cfg.Sampler); err != nil {
		return nil, err
	}
	if err := expandObsidianoidPaths(&cfg.Obsidianoid); err != nil {
		return nil, err
	}
	if err := expandMultisshPaths(&cfg.Multissh); err != nil {
		return nil, err
	}
	if err := normalizeMultissh(&cfg.Multissh); err != nil {
		return nil, err
	}
	if err := expandTaskmasterPaths(&cfg.Taskmaster); err != nil {
		return nil, err
	}
	if err := normalizeTaskmaster(&cfg.Taskmaster); err != nil {
		return nil, err
	}
	if err := expandCertmachinePaths(&cfg.Certmachine); err != nil {
		return nil, err
	}
	if err := normalizeCertmachine(&cfg.Certmachine); err != nil {
		return nil, err
	}
	if err := expandUtuberPaths(&cfg.Utuber); err != nil {
		return nil, err
	}
	if err := normalizeUtuber(&cfg.Utuber); err != nil {
		return nil, err
	}
	if err := expandAuthPaths(cfg, filepath.Dir(expanded)); err != nil {
		return nil, err
	}
	if err := expandAdminPaths(&cfg.Admin); err != nil {
		return nil, err
	}
	if err := expandIssueTrackerPaths(&cfg.IssueTracker); err != nil {
		return nil, err
	}
	if err := expandHaproxyPaths(&cfg.Haproxy); err != nil {
		return nil, err
	}
	normalizeHaproxy(&cfg.Haproxy)
	if err := normalizeTermsvc(&cfg.Termsvc); err != nil {
		return nil, err
	}
	if err := expandSmbeditPaths(&cfg.Smbedit); err != nil {
		return nil, err
	}
	if err := expandAgentflowPaths(&cfg.Agentflow); err != nil {
		return nil, err
	}
	if err := normalizeAgentflow(&cfg.Agentflow); err != nil {
		return nil, err
	}
	if err := expandTermsvcPaths(&cfg.Termsvc); err != nil {
		return nil, err
	}
	if cfg.Botchat.DataDir == "" {
		cfg.Botchat.DataDir = "/opt/unified-webapp/data/botchat"
	}
	if err := botchatconfig.Finalize(&cfg.Botchat); err != nil {
		return nil, err
	}
	if cfg.TLSCert != "" {
		if cfg.TLSCert, err = ExpandPath(cfg.TLSCert); err != nil {
			return nil, err
		}
	}
	if cfg.TLSKey != "" {
		if cfg.TLSKey, err = ExpandPath(cfg.TLSKey); err != nil {
			return nil, err
		}
	}
	applyServerDefaults(cfg)
	return cfg, nil
}

// applyServerDefaults normalizes cfg.Server and copies the effective SSE
// subscriber cap into each SSE-serving module's config, mirroring the
// path-expansion pattern used elsewhere in Load.
func applyServerDefaults(cfg *Config) {
	max := cfg.Server.SSEMaxSubscribers
	if max <= 0 {
		max = DefaultSSEMaxSubscribers
	}
	cfg.Grocery.SSEMaxSubscribers = max
	cfg.Todo.SSEMaxSubscribers = max
	cfg.Slideshow.SSEMaxSubscribers = max
	cfg.Obsidianoid.SSEMaxSubscribers = max
	cfg.Taskmaster.SSEMaxSubscribers = max
	cfg.Haproxy.SSEMaxSubscribers = max
	cfg.Agentflow.SSEMaxSubscribers = max
	cfg.Agentflow.ConfigPath = cfg.configPath
	if cfg.Server.SharedStaticDir == "" {
		cfg.Server.SharedStaticDir = "./web/shared"
	}
	cfg.Sampler.SharedStaticDir = cfg.Server.SharedStaticDir
}

func expandMenuserverPaths(m *MenuserverConfig) error {
	var err error
	if m.StaticDir, err = ExpandPath(m.StaticDir); err != nil {
		return err
	}
	if m.DataDir, err = ExpandPath(m.DataDir); err != nil {
		return err
	}
	return nil
}

// expandTimetrackerPaths expands ~ in the timetracker module's StaticDir
// and DataFile, mirroring expandGroceryPaths.
func expandTimetrackerPaths(t *TimetrackerConfig) error {
	var err error
	if t.StaticDir, err = ExpandPath(t.StaticDir); err != nil {
		return err
	}
	if t.DataFile, err = ExpandPath(t.DataFile); err != nil {
		return err
	}
	if t.ReportDB, err = ExpandPath(t.ReportDB); err != nil {
		return err
	}
	return nil
}

// expandSamplerPaths expands ~ in the sampler module's StaticDir, mirroring
// expandTimetrackerPaths.
func expandSamplerPaths(s *SamplerConfig) error {
	var err error
	if s.StaticDir, err = ExpandPath(s.StaticDir); err != nil {
		return err
	}
	return nil
}

func expandAdminPaths(a *AdminConfig) error {
	var err error
	if a.StaticDir, err = ExpandPath(a.StaticDir); err != nil {
		return err
	}
	return nil
}

func expandSlideshowPaths(s *SlideshowConfig) error {
	var err error
	if s.StaticDir, err = ExpandPath(s.StaticDir); err != nil {
		return err
	}
	if s.ImageDir, err = ExpandPath(s.ImageDir); err != nil {
		return err
	}
	if s.Music.AudioDir != "" {
		if s.Music.AudioDir, err = ExpandPath(s.Music.AudioDir); err != nil {
			return err
		}
	}
	return nil
}

func expandTodoPaths(t *TodoConfig) error {
	var err error
	if t.StaticDir, err = ExpandPath(t.StaticDir); err != nil {
		return err
	}
	if t.DataDir, err = ExpandPath(t.DataDir); err != nil {
		return err
	}
	return nil
}

func expandGroceryPaths(g *GroceryConfig) error {
	var err error
	if g.StaticDir, err = ExpandPath(g.StaticDir); err != nil {
		return err
	}
	if g.DataFile, err = ExpandPath(g.DataFile); err != nil {
		return err
	}
	return nil
}

func expandObsidianoidPaths(o *ObsidianoidConfig) error {
	var err error
	if o.StaticDir, err = ExpandPath(o.StaticDir); err != nil {
		return err
	}
	if o.DataDir, err = ExpandPath(o.DataDir); err != nil {
		return err
	}
	for i := range o.Vaults {
		if o.Vaults[i].Path, err = ExpandPath(o.Vaults[i].Path); err != nil {
			return err
		}
	}
	return nil
}

// expandAuthPaths makes Auth.DataDir, Auth.AdminPINFile, and every
// non-empty per-module PinFile (including modules.admin.pin_file, an
// accepted alternate spelling of the admin PIN source) absolute relative to
// the config file's directory (baseDir), mirroring the other expand*Paths
// functions but resolving against the config's location rather than the
// working directory.
func expandAuthPaths(cfg *Config, baseDir string) error {
	var err error
	if cfg.Auth.DataDir != "" {
		if cfg.Auth.DataDir, err = ExpandRelativeTo(cfg.Auth.DataDir, baseDir); err != nil {
			return err
		}
	}
	if cfg.Auth.AdminPINFile != "" {
		if cfg.Auth.AdminPINFile, err = ExpandRelativeTo(cfg.Auth.AdminPINFile, baseDir); err != nil {
			return err
		}
	}
	for key, m := range cfg.Auth.Modules {
		if m.PinFile == "" {
			continue
		}
		if m.PinFile, err = ExpandRelativeTo(m.PinFile, baseDir); err != nil {
			return err
		}
		cfg.Auth.Modules[key] = m
	}
	return nil
}

// ExpandRelativeTo expands a leading ~ via ExpandPath, then makes the result
// absolute: joined against baseDir if relative, and always run through
// filepath.Abs so the returned path is absolute even when baseDir itself is
// relative (e.g. the server was started with -config local-test/config.json).
// Absoluteness makes expansion idempotent, which internal/admin's live-apply
// pipeline depends on: it re-expands the handler's cached (already-expanded)
// config on every mutation, and a merely-joined relative result would be
// joined against baseDir a second time ("local-test/local-test/admin.pin").
func ExpandRelativeTo(path, baseDir string) (string, error) {
	expanded, err := ExpandPath(path)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(expanded) {
		expanded = filepath.Join(baseDir, expanded)
	}
	return filepath.Abs(expanded)
}

func expandMultisshPaths(m *MultisshConfig) error {
	var err error
	if m.StaticDir, err = ExpandPath(m.StaticDir); err != nil {
		return err
	}
	if m.SSHDir, err = ExpandPath(m.SSHDir); err != nil {
		return err
	}
	if m.UploadDir, err = ExpandPath(m.UploadDir); err != nil {
		return err
	}
	if m.HostsPath, err = ExpandPath(m.HostsPath); err != nil {
		return err
	}
	if m.BrowseRoot, err = ExpandPath(m.BrowseRoot); err != nil {
		return err
	}
	if m.KnownHostsPath, err = ExpandPath(m.KnownHostsPath); err != nil {
		return err
	}
	return nil
}

func expandTaskmasterPaths(t *TaskmasterConfig) error {
	var err error
	if t.StaticDir, err = ExpandPath(t.StaticDir); err != nil {
		return err
	}
	if t.DBPath, err = ExpandPath(t.DBPath); err != nil {
		return err
	}
	return nil
}

func expandCertmachinePaths(cm *CertmachineConfig) error {
	var err error
	if cm.StaticDir, err = ExpandPath(cm.StaticDir); err != nil {
		return err
	}
	if cm.DBPath, err = ExpandPath(cm.DBPath); err != nil {
		return err
	}
	if cm.LegacyImportDir, err = ExpandPath(cm.LegacyImportDir); err != nil {
		return err
	}
	return nil
}

func expandIssueTrackerPaths(it *IssueTrackerConfig) error {
	var err error
	if it.StaticDir, err = ExpandPath(it.StaticDir); err != nil {
		return err
	}
	if it.DBPath, err = ExpandPath(it.DBPath); err != nil {
		return err
	}
	return nil
}

// expandHaproxyPaths expands a leading ~ in every path-shaped field of the
// haproxy module config, mirroring the other expand*Paths helpers. The OS
// driver fills in any field left empty at Build time, so empty is left empty
// here.
func expandHaproxyPaths(h *HaproxyConfig) error {
	var err error
	for _, p := range []*string{
		&h.StaticDir, &h.DataDir, &h.ConfigPath, &h.CertsDir,
		&h.CrtListPath, &h.StatsSocketPath, &h.BackupDir, &h.CertMachine.CAFile,
	} {
		if *p, err = ExpandPath(*p); err != nil {
			return err
		}
	}
	return nil
}

// normalizeHaproxy applies the module's scalar defaults when the operator
// leaves a field at its zero value. Negative values are clamped to the
// default rather than rejected: unlike certmachine's validity days, a stray
// negative here is harmless and a boot failure would be worse.
func normalizeHaproxy(h *HaproxyConfig) {
	if h.BackupKeep <= 0 {
		h.BackupKeep = DefaultHaproxyBackupKeep
	}
	if h.ExpiryWarnDays <= 0 {
		h.ExpiryWarnDays = DefaultHaproxyExpiryWarnDays
	}
}

func expandSmbeditPaths(s *SmbeditConfig) error {
	var err error
	if s.StaticDir, err = ExpandPath(s.StaticDir); err != nil {
		return err
	}
	if s.DataDir, err = ExpandPath(s.DataDir); err != nil {
		return err
	}
	if s.PickerRoot, err = ExpandPath(s.PickerRoot); err != nil {
		return err
	}
	return nil
}

func expandAgentflowPaths(a *AgentflowConfig) error {
	var err error
	if a.StaticDir, err = ExpandPath(a.StaticDir); err != nil {
		return err
	}
	if a.DataDir, err = ExpandPath(a.DataDir); err != nil {
		return err
	}
	return nil
}

func expandTermsvcPaths(t *TermsvcConfig) error {
	var err error
	if t.StaticDir, err = ExpandPath(t.StaticDir); err != nil {
		return err
	}
	if t.SocketPath, err = ExpandPath(t.SocketPath); err != nil {
		return err
	}
	if t.DataDir, err = ExpandPath(t.DataDir); err != nil {
		return err
	}
	if t.HomesRoot, err = ExpandPath(t.HomesRoot); err != nil {
		return err
	}
	return nil
}

// normalizeCertmachine is the single validation point for
// default_validity_days and expiry_warn_days (FR-1). Zero means "unset" and
// takes the default; negative is an operator error and is rejected, naming
// the field. certmachine.Build trusts the result and does not re-check.
func normalizeCertmachine(cm *CertmachineConfig) error {
	switch {
	case cm.DefaultValidityDays < 0:
		return fmt.Errorf("certmachine: default_validity_days must be at least 0, got %d", cm.DefaultValidityDays)
	case cm.DefaultValidityDays == 0:
		cm.DefaultValidityDays = DefaultCertValidityDays
	}
	switch {
	case cm.ExpiryWarnDays < 0:
		return fmt.Errorf("certmachine: expiry_warn_days must be at least 0, got %d", cm.ExpiryWarnDays)
	case cm.ExpiryWarnDays == 0:
		cm.ExpiryWarnDays = DefaultExpiryWarnDays
	}
	return nil
}

// normalizeMultissh is the single validation point for max_sessions (FR-N1).
// Zero means "unset" and takes the default; negative is an operator error and
// is rejected; an absurdly large value is a typo and is clamped with a warning
// rather than refused. multissh.Build trusts the result and does not re-check.
func normalizeMultissh(m *MultisshConfig) error {
	switch {
	case m.MaxSessions < 0:
		return fmt.Errorf("multissh: max_sessions must be at least 1, got %d", m.MaxSessions)
	case m.MaxSessions == 0:
		m.MaxSessions = DefaultMaxSessions
	case m.MaxSessions > MaxMaxSessions:
		log.Printf("multissh: max_sessions %d exceeds the maximum of %d; clamping to %d", m.MaxSessions, MaxMaxSessions, MaxMaxSessions)
		m.MaxSessions = MaxMaxSessions
	}
	return nil
}

// normalizeTaskmaster is the single validation point for
// taskmaster.progress_interval_ms (plan Q3/§4.8). Zero means "unset" and
// takes the 2000ms default (today's cadence); negative is an operator error
// and is rejected; a value outside [MinTaskmasterProgressIntervalMs,
// MaxTaskmasterProgressIntervalMs] is clamped with a log line rather than
// refused, so the 2s floor can never be configured away. taskmaster.Open
// trusts the resolved value and does not re-validate.
func normalizeTaskmaster(t *TaskmasterConfig) error {
	switch {
	case t.ProgressIntervalMs < 0:
		return fmt.Errorf("taskmaster: progress_interval_ms must be >= 0")
	case t.ProgressIntervalMs == 0:
		t.ProgressIntervalMs = DefaultTaskmasterProgressIntervalMs
	case t.ProgressIntervalMs < MinTaskmasterProgressIntervalMs:
		log.Printf("taskmaster: progress_interval_ms %d below minimum %d; clamping", t.ProgressIntervalMs, MinTaskmasterProgressIntervalMs)
		t.ProgressIntervalMs = MinTaskmasterProgressIntervalMs
	case t.ProgressIntervalMs > MaxTaskmasterProgressIntervalMs:
		log.Printf("taskmaster: progress_interval_ms %d exceeds %d (progress must update at least every 2s); clamping", t.ProgressIntervalMs, MaxTaskmasterProgressIntervalMs)
		t.ProgressIntervalMs = MaxTaskmasterProgressIntervalMs
	}
	return nil
}

// expandUtuberPaths expands ~ in the utuber directories. PythonBin is
// deliberately not expanded: a ~-relative interpreter is not a supported
// form, and expanding it would let the settings-menu validation regex pass a
// value that then names a different file.
func expandUtuberPaths(u *UtuberConfig) error {
	var err error
	if u.StaticDir, err = ExpandPath(u.StaticDir); err != nil {
		return err
	}
	if u.DownloadDir, err = ExpandPath(u.DownloadDir); err != nil {
		return err
	}
	if u.CookiesFile != "" {
		if u.CookiesFile, err = ExpandPath(u.CookiesFile); err != nil {
			return err
		}
	}
	return nil
}

// normalizeUtuber is the single validation point for the utuber module's
// worker count and interpreter default. Zero workers means "unset" and takes
// the default; negative is an operator error and is rejected; an absurdly
// large value is a typo and is clamped with a warning rather than refused.
// utuber.Build trusts the result and does not re-validate.
func normalizeUtuber(u *UtuberConfig) error {
	switch {
	case u.Workers < 0:
		return fmt.Errorf("utuber: workers must be at least 1, got %d", u.Workers)
	case u.Workers == 0:
		u.Workers = DefaultUtuberWorkers
	case u.Workers > MaxUtuberWorkers:
		log.Printf("utuber: workers %d exceeds the maximum of %d; clamping to %d", u.Workers, MaxUtuberWorkers, MaxUtuberWorkers)
		u.Workers = MaxUtuberWorkers
	}
	if u.PythonBin == "" {
		u.PythonBin = DefaultUtuberPythonBin
	}
	return nil
}

// normalizeTermsvc is the single validation point for the termsvc module's
// max_sessions and ring_bytes (FR-7). Zero max_sessions means "unset" and
// takes the default of 64; negative is an operator error and is rejected.
// Ring bytes default if zero; negative is an operator error.
func normalizeTermsvc(t *TermsvcConfig) error {
	switch {
	case t.MaxSessions < 0:
		return fmt.Errorf("termsvc: max_sessions must be at least 0, got %d", t.MaxSessions)
	case t.MaxSessions == 0:
		t.MaxSessions = DefaultTermsvcMaxSessions
	}
	if t.RingBytes < 0 {
		return fmt.Errorf("termsvc: ring_bytes must be at least 0, got %d", t.RingBytes)
	}
	if t.RingBytes == 0 {
		t.RingBytes = DefaultRingBytes
	}
	return nil
}

// WriteDefault writes a default config to path if the file does not already exist.
func WriteDefault(path string) error {
	expanded, err := ExpandPath(path)
	if err != nil {
		return err
	}
	if _, err := os.Stat(expanded); err == nil {
		return nil
	}
	data, err := json.MarshalIndent(DefaultConfig(), "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(expanded, data, 0600)
}

// normalizeAgentflow is the single validation point for
// agentflow.memory_per_command_gb. A missing (zero) value takes the default
// of 6; values below 1 are rejected. agentflow.Build trusts the result.
func normalizeAgentflow(a *AgentflowConfig) error {
	switch {
	case a.MemoryPerCommandGB == 0:
		a.MemoryPerCommandGB = 6
	case a.MemoryPerCommandGB < 1:
		return fmt.Errorf("agentflow: memory_per_command_gb must be at least 1, got %d", a.MemoryPerCommandGB)
	}
	return nil
}

// memberLocation describes where a top-level member lives (or would be
// inserted) in a JSON config file's bytes, as located by locateMember.
type memberLocation struct {
	found                bool
	valueStart, valueEnd int64
	insertAt             int64
	needsComma           bool
	indent               string
}

// locateMember walks data -- the raw bytes of a JSON config file -- locating
// the immediate (depth-1) member with the given key, mirroring locateAuthMember
// in internal/admin. It returns byte offsets into data.
func locateMember(data []byte, key string) (memberLocation, error) {
	dec := json.NewDecoder(bytes.NewReader(data))

	tok, err := dec.Token()
	if err != nil {
		return memberLocation{}, fmt.Errorf("config: config is not valid JSON: %w", err)
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return memberLocation{}, fmt.Errorf("config: config root is not a JSON object")
	}
	openBraceEnd := dec.InputOffset()

	var loc memberLocation
	var lastValueEnd int64 = -1
	haveIndent := false

	for dec.More() {
		preKeyOffset := dec.InputOffset()
		keyTok, err := dec.Token()
		if err != nil {
			return memberLocation{}, fmt.Errorf("config: reading config: %w", err)
		}
		k, ok := keyTok.(string)
		if !ok {
			return memberLocation{}, fmt.Errorf("config: config object has a non-string key")
		}
		keyEndOffset := dec.InputOffset()

		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return memberLocation{}, fmt.Errorf("config: reading config member %q: %w", k, err)
		}
		valueEnd := dec.InputOffset()
		valueStart := valueEnd - int64(len(raw))

		segment := data[preKeyOffset:keyEndOffset]
		nl := bytes.LastIndexByte(segment, '\n')
		if nl != -1 {
			rest := segment[nl+1:]
			q := bytes.IndexByte(rest, '"')
			if q != -1 {
				ind := string(rest[:q])
				if !haveIndent {
					loc.indent = ind
					haveIndent = true
				}
				if k == key {
					loc.indent = ind
				}
			}
		}

		if k == key {
			loc.found = true
			loc.valueStart = valueStart
			loc.valueEnd = valueEnd
		}

		lastValueEnd = valueEnd
	}

	if _, err := dec.Token(); err != nil {
		return memberLocation{}, fmt.Errorf("config: reading config: %w", err)
	}

	if !loc.found {
		if lastValueEnd >= 0 {
			loc.insertAt = lastValueEnd
			loc.needsComma = true
		} else {
			loc.insertAt = openBraceEnd
			loc.needsComma = false
		}
		if loc.indent == "" {
			loc.indent = "  "
		}
	}

	return loc, nil
}

// SpliceAgentflowMemoryPerCommandGB reads the config file at path, sets only
// agentflow.memory_per_command_gb to gb, and writes the result back atomically
// via a temp file plus rename, preserving the file's permissions and every
// other entry. Read/write errors are returned without changing the file.
func SpliceAgentflowMemoryPerCommandGB(path string, gb int) error {
	expanded, err := ExpandPath(path)
	if err != nil {
		return fmt.Errorf("config: expanding path: %w", err)
	}

	data, err := os.ReadFile(expanded)
	if err != nil {
		return fmt.Errorf("config: reading config %s: %w", expanded, err)
	}
	info, err := os.Stat(expanded)
	if err != nil {
		return fmt.Errorf("config: stat config %s: %w", expanded, err)
	}
	mode := info.Mode().Perm()

	topLoc, err := locateMember(data, "agentflow")
	if err != nil {
		return err
	}

	var out bytes.Buffer
	out.Grow(len(data) + 64)

	if !topLoc.found {
		out.Write(data[:topLoc.insertAt])
		if topLoc.needsComma {
			out.WriteString(",\n")
		} else {
			out.WriteString("\n")
		}
		out.WriteString(topLoc.indent)
		out.WriteString(`"agentflow": `)
		fmt.Fprintf(&out, `{"memory_per_command_gb":%d}`, gb)
		out.Write(data[topLoc.insertAt:])
	} else {
		sub := data[topLoc.valueStart:topLoc.valueEnd]
		nestedLoc, err := locateMember(sub, "memory_per_command_gb")
		if err != nil {
			return err
		}
		if nestedLoc.found {
			globalStart := topLoc.valueStart + nestedLoc.valueStart
			globalEnd := topLoc.valueStart + nestedLoc.valueEnd
			out.Write(data[:globalStart])
			out.WriteString(strconv.Itoa(gb))
			out.Write(data[globalEnd:])
		} else {
			globalInsertAt := topLoc.valueStart + nestedLoc.insertAt
			out.Write(data[:globalInsertAt])
			if nestedLoc.needsComma {
				out.WriteString(",\n")
			} else {
				out.WriteString("\n")
			}
			out.WriteString(nestedLoc.indent)
			out.WriteString(`"memory_per_command_gb": `)
			out.WriteString(strconv.Itoa(gb))
			out.Write(data[globalInsertAt:])
		}
	}

	dir := filepath.Dir(expanded)
	tmp, err := os.CreateTemp(dir, ".agentflow-memory-*.tmp")
	if err != nil {
		return fmt.Errorf("config: creating temp config file: %w", err)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return fmt.Errorf("config: setting temp config file permissions: %w", err)
	}
	if _, err := tmp.Write(out.Bytes()); err != nil {
		tmp.Close()
		return fmt.Errorf("config: writing temp config file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("config: closing temp config file: %w", err)
	}
	if err := os.Rename(tmpPath, expanded); err != nil {
		return fmt.Errorf("config: replacing config file: %w", err)
	}
	return nil
}
