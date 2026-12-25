package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// replyPolicy is sent with every reply: they are data, never a page to run.
const replyPolicy = "default-src 'none'; frame-ancestors 'none'"

// server answers the page of one repo on 127.0.0.1.
type server struct {
	root  string
	term  terminal
	draft string
	token string
	// host is what the page names in its Host header, and url is where the page sends its requests
	host   string
	origin string
	url    string
	listen net.Listener
	http   *http.Server
}

func newServer(root, session string, term terminal) (*server, error) {
	draft, err := draftPath(session, root)
	if err != nil {
		return nil, err
	}
	listen, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	secret := make([]byte, 24)
	_, _ = rand.Read(secret) // never fails
	s := &server{root: root, term: term, draft: draft, listen: listen, token: base64.RawURLEncoding.EncodeToString(secret)}
	s.host = listen.Addr().String()
	s.origin = "http://" + s.host
	s.url = s.origin + "/" + s.token + "/"
	// a page that closes in the middle of a request is no error worth a log line
	s.http = &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second, ErrorLog: log.New(io.Discard, "", 0)}
	return s, nil
}

func (s *server) serve() { _ = s.http.Serve(s.listen) }

// stop lets the replies under way finish.
func (s *server) stop() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = s.http.Shutdown(ctx)
	_ = s.listen.Close()
}

// ServeHTTP checks who is asking before anything else. A ServeMux would answer some paths by itself, before the check.
func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	token, name, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	// the Host check stops a web page that points its own domain at 127.0.0.1
	if r.Host != s.host || subtle.ConstantTimeCompare([]byte(token), []byte(s.token)) != 1 {
		fail(w, r, http.StatusForbidden, "refused")
		return
	}
	switch {
	case r.Method == http.MethodGet:
		s.get(w, r, name)
	case r.Method == http.MethodPost && name == "close":
		send(w, r, http.StatusOK, struct{}{})
		s.term.close()
	case r.Method == http.MethodPost && (name == "notes" || name == "settle" || name == "submit"):
		s.notes(w, r, name)
	default:
		fail(w, r, http.StatusNotFound, "no such page")
	}
}

func (s *server) get(w http.ResponseWriter, r *http.Request, name string) {
	query := r.URL.Query()
	path, group := query.Get("path"), query.Get("group")
	var data any
	var err error
	switch {
	case name == "tree":
		data, err = tree(s.root)
	case name == "notes":
		data, err = s.saved()
	case name == "ignored":
		data, err = ignoredFiles(s.root, ignoredBytes)
	case name == "folder":
		data, err = folder(s.root, path)
	case name == "file":
		data, err = markedFile(s.root, path, query.Get("old"))
	case name == "diff" && (group == "staged" || group == "unstaged" || group == "untracked"):
		data, err = diff(s.root, path, query.Get("old"), group)
	default:
		fail(w, r, http.StatusNotFound, "no such page")
		return
	}
	switch {
	case errors.Is(err, errRefused):
		fail(w, r, http.StatusForbidden, "This path leads outside the repo.")
	case err != nil:
		fail(w, r, http.StatusInternalServerError, err.Error())
	default:
		send(w, r, http.StatusOK, data)
	}
}

// saved returns the draft with every note where its lines are now.
func (s *server) saved() (draft, error) {
	d, err := loadDraft(s.draft)
	if err != nil {
		return d, err
	}
	all := d.Notes[:len(d.Notes):len(d.Notes)]
	if d.Editing != nil {
		all = append(all, d.Editing)
	}
	settle(s.root, all)
	return d, nil
}

func (s *server) notes(w http.ResponseWriter, r *http.Request, name string) {
	if r.ContentLength < 0 {
		fail(w, r, http.StatusLengthRequired, "no size given")
		return
	}
	if r.ContentLength > maxBytes {
		fail(w, r, http.StatusRequestEntityTooLarge, fmt.Sprintf("The notes are too large: over %s bytes.", commas(maxBytes)))
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		fail(w, r, http.StatusBadRequest, err.Error())
		return
	}
	d, err := parseDraft(body)
	if err != nil {
		fail(w, r, http.StatusBadRequest, err.Error())
		return
	}
	switch name {
	case "notes":
		if err := saveDraft(s.draft, d); err != nil {
			fail(w, r, http.StatusInternalServerError, fmt.Sprintf("The notes are not saved: %v", err))
			return
		}
		send(w, r, http.StatusOK, struct{}{})
	case "settle":
		settle(s.root, d.Notes)
		send(w, r, http.StatusOK, d)
	case "submit":
		if len(d.Notes) == 0 {
			fail(w, r, http.StatusBadRequest, "no notes to submit")
			return
		}
		if err := s.submit(d.Notes); err != nil {
			fail(w, r, http.StatusInternalServerError, fmt.Sprintf("The notes are not submitted: %v", err))
			return
		}
		send(w, r, http.StatusOK, struct{}{})
		s.term.close()
	}
}

// submit writes the notes to a file and types its path into the pane.
func (s *server) submit(notes []*note) error {
	settle(s.root, notes)
	dir, err := workdir()
	if err != nil {
		return err
	}
	review := filepath.Join(dir, "review-"+randomHex(4)+".md")
	if err := os.WriteFile(review, []byte(reviewText(s.root, notes)), 0o600); err != nil {
		return err
	}
	// typed while the page is open, so a refusal can still be shown there; the process ends soon after it closes
	if err := s.term.typeLine("Address my code review notes in " + review); err != nil {
		return err
	}
	return removeFile(s.draft)
}

func fail(w http.ResponseWriter, r *http.Request, code int, why string) {
	send(w, r, code, map[string]string{"error": why})
}

func send(w http.ResponseWriter, r *http.Request, code int, data any) {
	body, err := json.Marshal(data)
	if err != nil {
		code, body = http.StatusInternalServerError, []byte(`{"error": "the reply can't be written as JSON"}`)
	}
	head := w.Header()
	head.Set("Content-Type", "application/json; charset=utf-8")
	head.Set("Content-Length", strconv.Itoa(len(body)))
	head.Set("Cache-Control", "no-store")
	head.Set("X-Content-Type-Options", "nosniff")
	head.Set("Referrer-Policy", "no-referrer")
	head.Set("Content-Security-Policy", replyPolicy)
	// the page is a local file, whose origin is "null"; the token in the path still keeps other pages out
	if r.Header.Get("Origin") == "null" {
		head.Set("Access-Control-Allow-Origin", "null")
	}
	w.WriteHeader(code)
	_, _ = w.Write(body)
	// closing the page can end the process, so the reply must be out before that
	_ = http.NewResponseController(w).Flush()
}
