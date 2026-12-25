package peerclient

// Visibility is the read-only peer-board projection. Effort IDs are scoped to
// the reporting host and must never be used to address local efforts.
type Visibility struct {
	Version      int                 `json:"version"`
	Platform     string              `json:"platform"`
	Architecture string              `json:"architecture"`
	Capabilities []string            `json:"capabilities"`
	Host         HostCapacity        `json:"host"`
	Capacity     []VisibilityBackend `json:"capacity"`
	Blocker      string              `json:"blocker,omitempty"`
	Projects     []VisibilityProject `json:"projects"`
}

type VisibilityBackend struct {
	Name      string  `json:"name"`
	Slots     int     `json:"slots"`
	Running   *int    `json:"running"`
	RestUntil []int64 `json:"rest_until"`
}

type VisibilityProject struct {
	Slug    string             `json:"slug"`
	Efforts []VisibilityEffort `json:"efforts"`
}

type VisibilityEffort struct {
	ID          int64             `json:"id"`
	Title       string            `json:"title"`
	Status      string            `json:"status"`
	RunState    string            `json:"run_state"`
	ResultState string            `json:"result_state,omitempty"`
	Progress    map[string]int    `json:"progress"`
	Blockers    []VisibilityBlock `json:"blockers"`
}

type VisibilityBlock struct {
	Task string `json:"task,omitempty"`
	Kind string `json:"kind"`
}

const VisibilityVersion = 1

// HostCapacity is a host-wide point-in-time sample. Nil measurements are
// unavailable; numeric zero is a successful reading.
type HostCapacity struct { // a figure that is not known is left out
	SampledAt   int64    `json:"sampled_at"`
	Cores       int      `json:"cores"`
	Load1m      *float64 `json:"load_1m,omitempty"`
	MemoryFree  *uint64  `json:"memory_free_bytes,omitempty"`
	MemoryTotal *uint64  `json:"memory_total_bytes,omitempty"`
	Processors  *float64 `json:"processors_busy,omitempty"` // percent in use
	DiskBusy    *float64 `json:"disk_busy,omitempty"`       // percent of the time that the disks were busy
	DiskFree    *uint64  `json:"disk_free_bytes,omitempty"`
	DiskTotal   *uint64  `json:"disk_total_bytes,omitempty"`
	Executing   *int     `json:"executing_stages,omitempty"`
}
