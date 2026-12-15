package main

import (
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"strings"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/bc-aeps-agent-till-commission/internal/till"
)

// maxBodyBytes caps every request body. The interface never sends anything
// large.
const maxBodyBytes = 1 << 20 // 1 MiB

// Server wires the local web interface and the JSON API over one Store.
// Everything is same-origin: the interface is served from the binary and talks
// to /api on the same loopback address. There is no other origin involved and
// no outbound request of any kind.
type Server struct {
	store *Store
	ui    fs.FS
	mux   *http.ServeMux
	now   func() time.Time
}

// NewServer builds the router.
func NewServer(store *Store, ui fs.FS) *Server {
	s := &Server{store: store, ui: ui, mux: http.NewServeMux(), now: time.Now}
	s.routes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// A local tool still sets the headers that stop a stray page in another
	// tab from reading somebody's till.
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	s.mux.Handle("GET /", http.FileServerFS(s.ui))

	s.mux.HandleFunc("GET /api/state", s.handleState)
	s.mux.HandleFunc("GET /api/day-close", s.handleDayClose)
	s.mux.HandleFunc("GET /api/earnings", s.handleEarnings)
	s.mux.HandleFunc("GET /api/ledger.csv", s.handleLedgerCSV)
	s.mux.HandleFunc("GET /api/day-close.csv", s.handleDayCloseCSV)

	// One append endpoint for every kind of entry. There is no edit endpoint
	// and no delete endpoint, because the register is append-only: a
	// correction is a new entry.
	s.mux.HandleFunc("POST /api/entry", s.handleAppend)
	s.mux.HandleFunc("PUT /api/rate", s.handlePutRate)
	s.mux.HandleFunc("PUT /api/settings", s.handlePutSettings)
}

// ---------- reads ----------

type ledgerRow struct {
	till.Entry
	Status     till.Status `json:"status"`
	CashPaise  int64       `json:"cashLegPaise"`
	FloatPaise int64       `json:"floatLegPaise"`
}

type stateResponse struct {
	Today       string          `json:"today"`
	DataFile    string          `json:"dataFile"`
	Settings    till.Settings   `json:"settings"`
	Rates       till.RateCard   `json:"rates"`
	Kinds       []till.KindInfo `json:"kinds"`
	Services    []till.KindInfo `json:"services"`
	Balances    *till.State     `json:"balances"`
	Runway      till.Runway     `json:"runway"`
	Rows        []ledgerRow     `json:"rows"`
	Days        []string        `json:"days"`
	Unconfirmed []string        `json:"unconfirmed"`
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	out := stateResponse{
		Today:    s.now().Format(till.DayLayout),
		DataFile: s.store.Path(),
		Kinds:    till.AllKinds(),
		Services: till.Services(),
		Rows:     []ledgerRow{},
		Days:     []string{},
	}
	s.store.Read(func(l *till.Ledger) {
		out.Settings = l.Settings
		out.Rates = l.Rates
		out.Balances = l.Replay()
		out.Runway = l.FloatRunway()
		out.Days = append(out.Days, l.Days()...)
		out.Unconfirmed = l.Rates.Unconfirmed(nil)
		// Newest first: the counter wants to see what just happened.
		for i := len(l.Entries) - 1; i >= 0; i-- {
			entry := l.Entries[i]
			row := ledgerRow{Entry: entry, Status: out.Balances.StatusOf(entry.Seq)}
			row.CashPaise, row.FloatPaise = out.Balances.Legs(entry.Seq)
			out.Rows = append(out.Rows, row)
		}
	})
	if out.Unconfirmed == nil {
		out.Unconfirmed = []string{}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleDayClose(w http.ResponseWriter, r *http.Request) {
	day := strings.TrimSpace(r.URL.Query().Get("day"))
	var out till.DayClose
	var err error
	s.store.Read(func(l *till.Ledger) {
		out, err = l.CloseDay(day, s.now())
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleEarnings(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	from, to := strings.TrimSpace(query.Get("from")), strings.TrimSpace(query.Get("to"))
	if from != "" {
		if _, err := time.Parse(till.DayLayout, from); err != nil {
			writeError(w, http.StatusBadRequest, fmt.Errorf("%q is not a date in the form YYYY-MM-DD", from))
			return
		}
	}
	if to != "" {
		if _, err := time.Parse(till.DayLayout, to); err != nil {
			writeError(w, http.StatusBadRequest, fmt.Errorf("%q is not a date in the form YYYY-MM-DD", to))
			return
		}
	}
	var out till.Earnings
	s.store.Read(func(l *till.Ledger) { out = l.EarningsBetween(from, to) })
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleLedgerCSV(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	// The filename carries no identifier of any kind.
	w.Header().Set("Content-Disposition", `attachment; filename="bc-till-ledger.csv"`)
	// The status line goes out with the first byte, so a write that fails
	// part-way can only stop. Nothing is lost: an export does not touch the
	// data file and the operator simply downloads it again.
	s.store.Read(func(l *till.Ledger) {
		_ = till.WriteLedgerCSV(w, l)
	})
}

func (s *Server) handleDayCloseCSV(w http.ResponseWriter, r *http.Request) {
	day := strings.TrimSpace(r.URL.Query().Get("day"))
	var close till.DayClose
	var err error
	s.store.Read(func(l *till.Ledger) {
		close, err = l.CloseDay(day, s.now())
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="bc-till-day-close.csv"`)
	_ = till.WriteDayCloseCSV(w, close)
}

// ---------- the one write that adds to the log ----------

type appendResponse struct {
	Entry    till.Entry  `json:"entry"`
	Balances *till.State `json:"balances"`
	Runway   till.Runway `json:"runway"`
}

func (s *Server) handleAppend(w http.ResponseWriter, r *http.Request) {
	var in till.Entry
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	// Nothing the client sends decides these: the sequence number and the
	// recording time are the tool's, and a client-supplied commission snapshot
	// would be a way to write earnings by hand.
	in.Seq = 0
	in.RecordedAt = time.Time{}
	in.Commission = till.Commission{}

	out := appendResponse{}
	if err := s.store.Write(func(l *till.Ledger) error {
		saved, err := l.Append(in, s.now())
		if err != nil {
			return err
		}
		out.Entry = saved
		return nil
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.store.Read(func(l *till.Ledger) {
		out.Balances = l.Replay()
		out.Runway = l.FloatRunway()
	})
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handlePutRate(w http.ResponseWriter, r *http.Request) {
	var in till.ServiceRate
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	service, err := till.ParseKind(string(in.Service))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	in.Service = service
	if err := s.store.Write(func(l *till.Ledger) error { return l.Rates.Put(in) }); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.handleState(w, r)
}

type settingsRequest struct {
	Settings *till.Settings `json:"settings"`
	GST      *till.GST      `json:"gst"`
}

func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	var in settingsRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.store.Write(func(l *till.Ledger) error {
		if in.GST != nil {
			if err := in.GST.Validate(); err != nil {
				return err
			}
			l.Rates.GST = *in.GST
		}
		if in.Settings != nil {
			if in.Settings.FloatFloorPaise < 0 {
				return fmt.Errorf("a float floor cannot be negative")
			}
			l.Settings = *in.Settings
		}
		return nil
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.handleState(w, r)
}

// ---------- plumbing ----------

func decodeBody(r *http.Request, target any) error {
	decoder := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("could not read the request: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(true)
	_ = encoder.Encode(payload)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
