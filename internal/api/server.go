package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/uk63/resomatcha/internal/capture"
	"github.com/uk63/resomatcha/internal/dsp"
	"github.com/uk63/resomatcha/internal/input"
	"github.com/uk63/resomatcha/internal/library"
	"github.com/uk63/resomatcha/internal/session"
)

const (
	MaxJSONBytes   = 1 * 1024 * 1024
	MaxUploadBytes = 192 * 1024 * 1024
)

var (
	maxUploadBytes int64 = MaxUploadBytes
	maxImportBytes int64 = library.MaxLibraryBytes + (1 << 20)
)

// Server wires all HTTP endpoints, embedded static assets, CSRF checks, and security headers.
type Server struct {
	lib      *library.Service
	live     *session.Manager
	staticFS fs.FS
	logger   *slog.Logger
	mux      *http.ServeMux
	upload   chan struct{}
	pack     chan struct{}
}

// NewServer creates a ready-to-serve http.Handler.
func NewServer(lib *library.Service, live *session.Manager, staticFS fs.FS, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	s := &Server{
		lib:      lib,
		live:     live,
		staticFS: staticFS,
		logger:   logger,
		mux:      http.NewServeMux(),
		upload:   make(chan struct{}, 1),
		pack:     make(chan struct{}, 1),
	}
	s.routes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	setSecurityHeaders(w)
	if strings.Contains(r.URL.Path, "..") || strings.Contains(r.URL.RawPath, "..") {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "Not found"})
		return
	}
	s.mux.ServeHTTP(w, r)
}

func setSecurityHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Content-Security-Policy",
		"default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; "+
			"script-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'")
	h.Set("Cache-Control", "no-store")
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	payload, err := json.Marshal(data)
	if err != nil {
		status = http.StatusInternalServerError
		payload = []byte(`{"error":"failed to encode response"}`)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
	if status >= 400 {
		w.Header().Set("Connection", "close")
	}
	w.WriteHeader(status)
	_, _ = w.Write(payload)
}

func writeError(w http.ResponseWriter, err error) {
	var le *library.Error
	if errors.As(err, &le) {
		body := map[string]any{"error": le.Message}
		if le.Details != nil {
			body["details"] = le.Details
		}
		writeJSON(w, le.Status, body)
		return
	}
	writeJSON(w, http.StatusInternalServerError, map[string]any{"error": fmt.Sprintf("Internal server error: %v", err)})
}

func checkSameOrigin(r *http.Request) error {
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")), "cross-site") {
		return library.NewError(403, "Cross-site POST request rejected")
	}
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin != "" {
		u, err := url.Parse(origin)
		host := strings.ToLower(strings.TrimSpace(r.Host))
		if err != nil || host == "" || u.Host == "" || strings.ToLower(u.Host) != host {
			return library.NewError(403, "Cross-origin POST request rejected")
		}
	}
	return nil
}

func readJSON(w http.ResponseWriter, r *http.Request, optional bool) (map[string]any, error) {
	limited := http.MaxBytesReader(w, r.Body, MaxJSONBytes)
	raw, err := io.ReadAll(limited)
	if err != nil {
		return nil, library.NewError(413, fmt.Sprintf("Payload exceeds limit (%d bytes)", MaxJSONBytes))
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 && optional {
		return map[string]any{}, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var out map[string]any
	if err := dec.Decode(&out); err != nil {
		return nil, library.NewError(400, fmt.Sprintf("Invalid JSON body: %v", err))
	}
	if out == nil {
		return nil, library.NewError(400, "JSON body must be an object")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, library.NewError(400, "Invalid JSON body: unexpected trailing data")
	}
	return out, nil
}

func (s *Server) serveStatic(w http.ResponseWriter, rel string) {
	clean := strings.TrimLeft(rel, "/")
	if clean == "" || strings.Contains(clean, `\`) {
		writeJSON(w, 404, map[string]any{"error": "Not found"})
		return
	}
	for _, seg := range strings.Split(clean, "/") {
		if seg == ".." || seg == "." || seg == "" {
			writeJSON(w, 404, map[string]any{"error": "Not found"})
			return
		}
	}
	data, err := fs.ReadFile(s.staticFS, clean)
	if err != nil {
		writeJSON(w, 404, map[string]any{"error": "Not found"})
		return
	}
	ctype := mime.TypeByExtension(path.Ext(clean))
	if ctype == "" {
		ctype = "application/octet-stream"
	} else if strings.HasPrefix(ctype, "text/") || strings.HasPrefix(ctype, "application/javascript") || strings.HasPrefix(ctype, "image/svg+xml") {
		if !strings.Contains(ctype, "charset=") {
			ctype += "; charset=utf-8"
		}
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(200)
	_, _ = w.Write(data)
}

func (s *Server) post(pattern string, fn func(w http.ResponseWriter, r *http.Request) error) {
	s.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "Method not allowed"})
			return
		}
		if err := checkSameOrigin(r); err != nil {
			writeError(w, err)
			return
		}
		switch pattern {
		case "/api/capture", "/api/library/unpack":
			select {
			case s.upload <- struct{}{}:
				defer func() { <-s.upload }()
			default:
				writeError(w, library.NewError(429, "Upload already in progress"))
				return
			}
		}
		if err := fn(w, r); err != nil {
			writeError(w, err)
		}
	})
}

func (s *Server) get(pattern string, fn func(w http.ResponseWriter, r *http.Request) error) {
	s.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "Method not allowed"})
			return
		}
		if err := fn(w, r); err != nil {
			writeError(w, err)
		}
	})
}

func (s *Server) routes() {
	s.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "Method not allowed"})
			return
		}
		switch r.URL.Path {
		case "/favicon.ico":
			w.WriteHeader(http.StatusNoContent)
		case "/", "/index.html":
			s.serveStatic(w, "index.html")
		default:
			if strings.HasPrefix(r.URL.Path, "/static/") {
				s.serveStatic(w, strings.TrimPrefix(r.URL.Path, "/static/"))
				return
			}
			writeJSON(w, 404, map[string]any{"error": fmt.Sprintf("Unknown endpoint: %s", r.URL.Path)})
		}
	})

	s.get("/api/health", func(w http.ResponseWriter, _ *http.Request) error {
		writeJSON(w, 200, s.lib.Health())
		return nil
	})
	s.get("/api/meta", func(w http.ResponseWriter, _ *http.Request) error {
		methods := map[string]string{}
		for k, v := range capture.Methods {
			methods[strconv.Itoa(k)] = v
		}
		capErrs := map[string]string{}
		for k, v := range capture.CaptureErrors {
			capErrs[strconv.Itoa(k)] = v
		}
		deviceDefault := ""
		pipedalIntegration := false
		if s.live != nil {
			deviceDefault = s.live.Defaults().Device
			pipedalIntegration = s.live.PiPedalIntegration()
		}
		writeJSON(w, 200, map[string]any{
			"version":             library.Version,
			"library_dir":         s.lib.LibraryDir,
			"instruments":         capture.Instruments,
			"pickups":             capture.Pickups,
			"methods":             methods,
			"capture_errors":      capErrs,
			"noise_options":       append([]int(nil), dsp.NoiseOptions...),
			"pipedal_integration": pipedalIntegration,
			"alsa_live_capture": map[string]any{
				"enabled":        true,
				"device_default": deviceDefault,
			},
		})
		return nil
	})
	s.get("/api/profiles", func(w http.ResponseWriter, _ *http.Request) error {
		res, err := s.lib.ListProfiles()
		if err != nil {
			return err
		}
		writeJSON(w, 200, res)
		return nil
	})
	s.get("/api/live/status", func(w http.ResponseWriter, _ *http.Request) error {
		writeJSON(w, 200, s.live.GetStatus())
		return nil
	})
	s.get("/api/live/devices", func(w http.ResponseWriter, _ *http.Request) error {
		writeJSON(w, 200, s.live.ListDevices())
		return nil
	})
	s.get("/api/library/pack", func(w http.ResponseWriter, _ *http.Request) error {
		select {
		case s.pack <- struct{}{}:
			defer func() { <-s.pack }()
		default:
			return library.NewError(http.StatusTooManyRequests, "Library backup already in progress")
		}
		data, filename, err := s.lib.PackLibrary()
		if err != nil {
			return err
		}
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
		w.WriteHeader(200)
		_, _ = w.Write(data)
		return nil
	})

	s.post("/api/inspect", func(w http.ResponseWriter, r *http.Request) error {
		body, err := readJSON(w, r, false)
		if err != nil {
			return err
		}
		res, err := capture.RunInspectPair(r.Context(), s.lib, body)
		if err != nil {
			return err
		}
		writeJSON(w, 200, res)
		return nil
	})
	s.post("/api/profiles/rename", func(w http.ResponseWriter, r *http.Request) error {
		body, err := readJSON(w, r, false)
		if err != nil {
			return err
		}
		p, err := input.ParseJSONString(body, "path", "", true)
		if err != nil {
			return library.NewError(400, err.Error())
		}
		nn, err := input.ParseJSONString(body, "new_name", "", true)
		if err != nil {
			return library.NewError(400, err.Error())
		}
		res, err := s.lib.RenameProfile(p, nn)
		if err != nil {
			return err
		}
		writeJSON(w, 200, res)
		return nil
	})
	s.post("/api/profiles/move-role", func(w http.ResponseWriter, r *http.Request) error {
		body, err := readJSON(w, r, false)
		if err != nil {
			return err
		}
		p, err := input.ParseJSONString(body, "path", "", true)
		if err != nil {
			return library.NewError(400, err.Error())
		}
		role, err := input.ParseJSONString(body, "role", "", true)
		if err != nil {
			return library.NewError(400, err.Error())
		}
		res, err := s.lib.MoveProfileRole(p, role)
		if err != nil {
			return err
		}
		writeJSON(w, 200, res)
		return nil
	})
	s.post("/api/profiles/delete", func(w http.ResponseWriter, r *http.Request) error {
		body, err := readJSON(w, r, false)
		if err != nil {
			return err
		}
		p, err := input.ParseJSONString(body, "path", "", true)
		if err != nil {
			return library.NewError(400, err.Error())
		}
		res, err := s.lib.DeleteProfile(p)
		if err != nil {
			return err
		}
		writeJSON(w, 200, res)
		return nil
	})
	s.post("/api/profiles/merge", func(w http.ResponseWriter, r *http.Request) error {
		body, err := readJSON(w, r, false)
		if err != nil {
			return err
		}
		mode, err := input.ParseJSONString(body, "mode", "merge", false)
		if err != nil {
			return library.NewError(400, err.Error())
		}
		outName, err := input.ParseJSONString(body, "output_name", "", true)
		if err != nil {
			return library.NewError(400, err.Error())
		}
		role, err := input.ParseJSONString(body, "role", "Source", false)
		if err != nil {
			return library.NewError(400, err.Error())
		}
		subdir, err := input.ParseJSONString(body, "subdir", "", true)
		if err != nil {
			return library.NewError(400, err.Error())
		}
		sources, err := input.ParseJSONStringSlice(body, "sources")
		if err != nil {
			return library.NewError(400, err.Error())
		}
		res, err := s.lib.MergeProfilesToFile(mode, sources, outName, role, subdir)
		if err != nil {
			return err
		}
		writeJSON(w, 200, res)
		return nil
	})
	s.post("/api/profiles/import", func(w http.ResponseWriter, r *http.Request) error {
		res, err := s.importProfiles(w, r)

		if err != nil {
			return err
		}
		writeJSON(w, 200, res)
		return nil
	})
	s.post("/api/library/unpack", func(w http.ResponseWriter, r *http.Request) error {
		form, err := parseMultipartUpload(w, r, maxUploadBytes, "Upload exceeds 192 MiB.", "")
		if err != nil {
			return err
		}
		defer form.RemoveAll()
		uploads := form.File["file"]
		if len(uploads) == 0 {
			uploads = form.File["files"]
		}
		if len(uploads) != 1 || !strings.EqualFold(path.Ext(uploads[0].Filename), ".zip") {
			return library.NewError(400, "Upload exactly one backup ZIP archive")
		}
		f, err := uploads[0].Open()
		if err != nil {
			return library.NewError(400, err.Error())
		}
		defer func() { _ = f.Close() }()
		res, err := s.lib.UnpackLibrary(f, uploads[0].Size, r.FormValue("target_subdir"))
		if err != nil {
			return err
		}
		writeJSON(w, 200, res)
		return nil
	})
	s.post("/api/capture", func(w http.ResponseWriter, r *http.Request) error {
		form, err := parseMultipartUpload(w, r, maxUploadBytes, "Upload exceeds 192 MiB.", "")
		if err != nil {
			return err
		}
		defer form.RemoveAll()
		uploads := form.File["files"]
		if len(uploads) == 0 {
			uploads = form.File["file"]
		}
		inst, err := input.ParseFormInt(r.FormValue("instrument"), "instrument", dsp.DefaultInstrumentID)
		if err != nil {
			return library.NewError(400, err.Error())
		}
		pickup, err := input.ParseFormInt(r.FormValue("pickup"), "pickup", dsp.DefaultPickupID)
		if err != nil {
			return library.NewError(400, err.Error())
		}
		noise, err := input.ParseFormFloat(r.FormValue("noise"), "noise", dsp.DefaultNoiseDB)
		if err != nil {
			return library.NewError(400, err.Error())
		}
		channel, err := input.ParseFormInt(r.FormValue("channel"), "channel", dsp.DefaultChannel)
		if err != nil {
			return library.NewError(400, err.Error())
		}
		ref, err := input.ParseFormBool(r.FormValue("reference"), "reference", false)
		if err != nil {
			return library.NewError(400, err.Error())
		}
		res, err := capture.RunCaptureWAV(r.Context(), s.lib, capture.CaptureParams{
			Mode:       strings.ToLower(strings.TrimSpace(defaultStr(r.FormValue("mode"), dsp.DefaultCaptureMode))),
			Instrument: inst,
			Pickup:     pickup,
			Role:       strings.TrimSpace(defaultStr(r.FormValue("role"), dsp.DefaultRole)),
			Noise:      noise,
			Channel:    channel,
			Name:       r.FormValue("name"),
			Subdir:     r.FormValue("subdir"),
			Reference:  ref,
			WAVFiles:   uploads,
		})
		if err != nil {
			return err
		}
		writeJSON(w, 200, res)
		return nil
	})

	// --- Live ALSA capture endpoints ---
	s.post("/api/live/level-check", func(w http.ResponseWriter, r *http.Request) error {
		body, err := readJSON(w, r, true)
		if err != nil {
			return err
		}
		res, err := s.live.LevelCheck(r.Context(), body)
		if err != nil {
			return err
		}
		writeJSON(w, 200, res)
		return nil
	})
	s.post("/api/live/session/start", func(w http.ResponseWriter, r *http.Request) error {
		body, err := readJSON(w, r, true)
		if err != nil {
			return err
		}
		res, err := s.live.StartSession(body)
		if err != nil {
			return err
		}
		writeJSON(w, 200, res)
		return nil
	})
	s.post("/api/live/session/select", func(w http.ResponseWriter, r *http.Request) error {
		body, err := readJSON(w, r, false)
		if err != nil {
			return err
		}
		pos, err := input.ParseJSONInt(body, "position", 0)
		if err != nil {
			return library.NewError(400, err.Error())
		}
		res, err := s.live.SelectPosition(r.Header.Get("X-ResoMatcha-Session"), pos)
		if err != nil {
			return err
		}
		writeJSON(w, 200, res)
		return nil
	})
	s.post("/api/live/guided/record", func(w http.ResponseWriter, r *http.Request) error {
		body, err := readJSON(w, r, true)
		if err != nil {
			return err
		}
		pos, err := input.ParseJSONIntPtr(body, "position")
		if err != nil {
			return library.NewError(400, err.Error())
		}
		noteDur, err := input.ParseJSONIntPtr(body, "note_duration_s")
		if err != nil {
			return library.NewError(400, err.Error())
		}
		res, err := s.live.RecordGuidedNote(r.Header.Get("X-ResoMatcha-Session"), r.Context(), pos, noteDur)
		if err != nil {
			return err
		}
		writeJSON(w, 200, res)
		return nil
	})
	s.post("/api/live/guided/retry-prev", func(w http.ResponseWriter, r *http.Request) error {
		body, err := readJSON(w, r, true)
		if err != nil {
			return err
		}
		pos, err := input.ParseJSONIntPtr(body, "position")
		if err != nil {
			return library.NewError(400, err.Error())
		}
		res, err := s.live.RetryPrevious(r.Header.Get("X-ResoMatcha-Session"), pos)
		if err != nil {
			return err
		}
		writeJSON(w, 200, res)
		return nil
	})
	s.post("/api/live/guided/skip", func(w http.ResponseWriter, r *http.Request) error {
		body, err := readJSON(w, r, true)
		if err != nil {
			return err
		}
		pos, err := input.ParseJSONIntPtr(body, "position")
		if err != nil {
			return library.NewError(400, err.Error())
		}
		res, err := s.live.SkipPosition(r.Header.Get("X-ResoMatcha-Session"), pos)
		if err != nil {
			return err
		}
		writeJSON(w, 200, res)
		return nil
	})
	s.post("/api/live/classic/start", func(w http.ResponseWriter, r *http.Request) error {
		if _, err := readJSON(w, r, true); err != nil {
			return err
		}
		res, err := s.live.StartClassicRecording(r.Header.Get("X-ResoMatcha-Session"))
		if err != nil {
			return err
		}
		writeJSON(w, 200, res)
		return nil
	})
	s.post("/api/live/classic/stop", func(w http.ResponseWriter, r *http.Request) error {
		if _, err := readJSON(w, r, true); err != nil {
			return err
		}
		res, err := s.live.StopClassicRecording(r.Header.Get("X-ResoMatcha-Session"))
		if err != nil {
			return err
		}
		writeJSON(w, 200, res)
		return nil
	})
	s.post("/api/live/session/save", func(w http.ResponseWriter, r *http.Request) error {
		body, err := readJSON(w, r, true)
		if err != nil {
			return err
		}
		res, err := s.live.SaveSession(r.Header.Get("X-ResoMatcha-Session"), r.Context(), body)
		if err != nil {
			return err
		}
		writeJSON(w, 200, res)
		return nil
	})
	s.post("/api/live/session/cancel", func(w http.ResponseWriter, r *http.Request) error {
		if _, err := readJSON(w, r, true); err != nil {
			return err
		}
		res, err := s.live.CancelSession(r.Header.Get("X-ResoMatcha-Session"))
		if err != nil {
			return err
		}
		writeJSON(w, 200, res)
		return nil
	})
}

func defaultStr(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}

func parseMultipartUpload(w http.ResponseWriter, r *http.Request, limit int64, tooLargeMsg, tooManyPartsMsg string) (*multipart.Form, error) {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	if err := r.ParseMultipartForm(2 << 20); err != nil {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
		var large *http.MaxBytesError
		if errors.As(err, &large) {
			return nil, library.NewError(http.StatusRequestEntityTooLarge, tooLargeMsg)
		}
		if errors.Is(err, multipart.ErrMessageTooLarge) {
			if tooManyPartsMsg != "" {
				return nil, library.NewError(http.StatusBadRequest, tooManyPartsMsg)
			}
			return nil, library.NewError(http.StatusRequestEntityTooLarge, tooLargeMsg)
		}
		return nil, library.NewError(http.StatusBadRequest, "Invalid multipart upload.")
	}
	return r.MultipartForm, nil
}

// Finish multipart cleanup and release the upload slot before the client
// can receive a preview and immediately submit its selection.
func (s *Server) importProfiles(w http.ResponseWriter, r *http.Request) (*library.ImportResult, error) {
	select {
	case s.upload <- struct{}{}:
		defer func() { <-s.upload }()
	default:
		return nil, library.NewError(429, "Upload already in progress")
	}
	form, err := parseMultipartUpload(w, r, maxImportBytes, "Upload exceeds 128 MiB.", library.DirectLimitMessage)
	if err != nil {
		return nil, err
	}
	defer form.RemoveAll()
	for key := range form.File {
		if key != "file" && key != "files" {
			return nil, library.NewError(400, "Unexpected upload field.")
		}
	}
	for key := range form.Value {
		if key != "role" && key != "selected" {
			return nil, library.NewError(400, "Unexpected form field.")
		}
	}
	headers := append(form.File["file"], form.File["files"]...)
	if len(headers) == 0 || len(headers) > library.MaxDirectFiles {
		return nil, library.NewError(400, library.DirectLimitMessage)
	}
	var uploads []library.Upload
	for _, header := range headers {
		// Multipart normally strips parent directories from filenames.
		_, params, err := mime.ParseMediaType(header.Header.Get("Content-Disposition"))
		if err != nil || params["filename"] != header.Filename {
			return nil, library.NewError(400, "Invalid upload filename.")
		}
		uploads = append(uploads, library.Upload{Name: header.Filename, Size: header.Size, Header: header})
	}
	var selected []string
	if values, ok := form.Value["selected"]; ok {
		if len(values) != 1 || len(values[0]) > MaxJSONBytes || json.Unmarshal([]byte(values[0]), &selected) != nil || selected == nil {
			return nil, library.NewError(400, "Invalid profile selection.")
		}
	}
	return s.lib.ImportProfiles(r.Context(), uploads, r.PostForm.Get("role"), selected)
}
