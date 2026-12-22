package engine

import (
	"sync"
	"sync/atomic"
	"time"
)

const (
	AppName       = "Flick"
	AppVersion    = "1.2.0"
	ProtoVersion  = 1
	DefaultPort   = 48555
	DiscoveryPort = 48555
	MulticastIP   = "239.255.70.75"
	ChunkSize     = 4 << 20 // 4 MiB
)

// DeviceInfo is what a device tells others about itself.
type DeviceInfo struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Platform string `json:"platform"` // windows, mac, linux, android, ios
	Model    string `json:"model,omitempty"`
	Port     int    `json:"port"`
	FP       string `json:"fp"`
	Version  string `json:"version"`
	Proto    int    `json:"proto"`
}

// Peer is another device this one knows about.
type Peer struct {
	DeviceInfo
	Addr     string    `json:"addr"`
	LastSeen time.Time `json:"lastSeen"`
	Online   bool      `json:"online"`
	Trusted  bool      `json:"trusted"`
	Manual   bool      `json:"manual"`
	Recent   bool      `json:"recent"`
	udpSeen  time.Time
}

// Item describes one entry of an offer.
type Item struct {
	FID   int    `json:"fid"`
	Rel   string `json:"rel"` // forward-slash relative path, first segment is the top-level name
	Size  int64  `json:"size"`
	MTime int64  `json:"mtime"` // unix milliseconds
	Dir   bool   `json:"dir,omitempty"`
}

// SourceRef is how the interface refers to something to send.
type SourceRef struct {
	Kind  string `json:"kind"` // path | uri | blob
	Ref   string `json:"ref"`
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	MTime int64  `json:"mtime"`
	Rel   string `json:"rel,omitempty"` // relative path including top folder (for items inside a picked folder)
	Dir   bool   `json:"dir,omitempty"`
}

// TFile is a per-file line shown in the interface.
type TFile struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	Done bool   `json:"done"`
	Path string `json:"path,omitempty"`
}

// Transfer states
const (
	StConnecting = "connecting"
	StPreparing  = "preparing"
	StWaiting    = "waiting" // waiting for the other side to accept / enter code
	StActive     = "active"
	StPaused     = "paused"
	StDone       = "done"
	StFailed     = "failed"
	StCancelled  = "cancelled"
	StDeclined   = "declined"
)

func terminal(state string) bool {
	switch state {
	case StDone, StFailed, StCancelled, StDeclined:
		return true
	}
	return false
}

// Transfer is one send or receive, as shown in Activity.
type Transfer struct {
	mu           sync.Mutex
	ID           string      `json:"id"`
	Dir          string      `json:"dir"`  // out | in
	Kind         string      `json:"kind"` // lan | code
	PeerID       string      `json:"peerId,omitempty"`
	PeerName     string      `json:"peerName,omitempty"`
	PeerPlatform string      `json:"peerPlatform,omitempty"`
	Title        string      `json:"title"`
	Count        int         `json:"count"`
	Total        int64       `json:"total"`
	Done         int64       `json:"done"`
	Speed        float64     `json:"speed"`
	State        string      `json:"state"`
	Error        string      `json:"error,omitempty"`
	Code         string      `json:"code,omitempty"`
	Text         string      `json:"text,omitempty"`
	SavedTo      string      `json:"savedTo,omitempty"`
	Resumed      int64       `json:"resumed,omitempty"`
	Started      time.Time   `json:"started"`
	ActiveAt     time.Time   `json:"activeAt,omitempty"`
	Finished     time.Time   `json:"finished,omitempty"`
	Files        []TFile     `json:"files,omitempty"`
	Retryable    bool        `json:"retryable,omitempty"`
	Sources      []SourceRef `json:"sources,omitempty"`
	Verified     bool        `json:"verified,omitempty"`

	doneBytes atomic.Int64
	lastBytes int64
	lastTick  time.Time
	dirty     bool
	ctrl      transferCtrl
}

type transferCtrl interface {
	pause()
	resume()
	cancel()
}

// view returns a JSON-safe copy.
func (t *Transfer) view() *Transfer {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.viewLocked()
}

func (t *Transfer) viewLocked() *Transfer {
	if t.State == StActive && t.ActiveAt.IsZero() {
		t.ActiveAt = time.Now()
	}
	v := &Transfer{
		ID: t.ID, Dir: t.Dir, Kind: t.Kind, PeerID: t.PeerID, PeerName: t.PeerName,
		PeerPlatform: t.PeerPlatform, Title: t.Title, Count: t.Count, Total: t.Total,
		Done: t.doneBytes.Load(), Speed: t.Speed, State: t.State, Error: t.Error,
		Code: t.Code, Text: t.Text, SavedTo: t.SavedTo, Resumed: t.Resumed,
		Started: t.Started, ActiveAt: t.ActiveAt, Finished: t.Finished, Retryable: t.Retryable, Verified: t.Verified,
		Sources: t.Sources,
	}
	if terminal(t.State) && t.State == StDone {
		v.Done = t.Total
	}
	n := len(t.Files)
	if n > 400 {
		n = 400
	}
	v.Files = append([]TFile(nil), t.Files[:n]...)
	return v
}

// Request is an incoming offer waiting for a decision.
type Request struct {
	ID           string   `json:"id"`
	PeerID       string   `json:"peerId"`
	PeerName     string   `json:"peerName"`
	PeerPlatform string   `json:"peerPlatform"`
	Trusted      bool     `json:"trusted"`
	Count        int      `json:"count"`
	Folders      int      `json:"folders"`
	Total        int64    `json:"total"`
	Names        []string `json:"names"`
	Text         string   `json:"text,omitempty"`
	Free         int64    `json:"free"`
	Created      int64    `json:"created"`
}

// Event is pushed to the interface.
type Event struct {
	T        string      `json:"t"`
	Peers    []*Peer     `json:"peers,omitempty"`
	Transfer *Transfer   `json:"transfer,omitempty"`
	Request  *Request    `json:"request,omitempty"`
	ID       string      `json:"id,omitempty"`
	Msg      string      `json:"msg,omitempty"`
	Level    string      `json:"level,omitempty"`
	Data     interface{} `json:"data,omitempty"`
}
