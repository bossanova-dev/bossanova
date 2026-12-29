package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/recurser/bossalib/contract/plugin/agentsession"
	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

// ExportConversation names the chat's rollout file, by its place under Codex's
// sessions folder.
func (s *Server) ExportConversation(_ context.Context, req *bossanovav1.ExportConversationRequest) (*bossanovav1.ExportConversationResponse, error) {
	if !agentsession.IsCanonicalUUID(req.GetAgentSessionId()) {
		return nil, status.Errorf(codes.InvalidArgument, "invalid codex session id %q", req.GetAgentSessionId())
	}
	resp := &bossanovav1.ExportConversationResponse{}
	root, err := codexSessionsRoot()
	if err != nil {
		return nil, err
	}
	path, err := findRolloutPathInWorkDir(root, req.GetWorkDir(), req.GetAgentSessionId())
	if err != nil {
		return resp, nil
	}
	name, err := filepath.Rel(root, path)
	if err != nil {
		return nil, err
	}
	resp.Files = []*bossanovav1.ConversationFile{{Name: filepath.ToSlash(name), Path: path}}
	return resp, nil
}

// ImportConversation files the rollout under this computer's sessions folder,
// as a conversation held in work_dir: Codex asks which folder to use when it
// resumes one recorded in another, and Bossanova reads only work_dir's.
func (s *Server) ImportConversation(_ context.Context, req *bossanovav1.ImportConversationRequest) (*bossanovav1.ImportConversationResponse, error) {
	id := req.GetAgentSessionId()
	if !agentsession.IsCanonicalUUID(id) {
		return nil, status.Errorf(codes.InvalidArgument, "invalid codex session id %q", id)
	}
	from, err := findRolloutPathInWorkDir(req.GetDirectory(), "", id)
	if err != nil {
		return &bossanovav1.ImportConversationResponse{}, nil
	}
	name, err := filepath.Rel(req.GetDirectory(), from)
	if err != nil {
		return nil, err
	}
	root, err := codexSessionsRoot()
	if err != nil {
		return nil, err
	}
	to := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return nil, err
	}
	out, err := os.CreateTemp(filepath.Dir(to), ".import-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.Remove(out.Name()) }()
	err = rewriteRollout(out, from, req.GetPreviousWorkDir(), req.GetWorkDir())
	if err := errors.Join(err, out.Close()); err != nil {
		return nil, fmt.Errorf("import the rollout: %w", err)
	}
	if err := os.Rename(out.Name(), to); err != nil {
		return nil, err
	}
	return &bossanovav1.ImportConversationResponse{IsImported: true}, nil
}

// rewriteRollout copies the rollout at from to w with the folder it ran in
// changed from old to now wherever Codex takes its folder from. What was said,
// and what the model was told of its surroundings, stay: Codex then tells it
// that the folder changed.
func rewriteRollout(w io.Writer, from, old, now string) error {
	in, err := os.Open(from) // #nosec G304 -- a file the daemon placed for this import
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	r := bufio.NewReader(in)
	for {
		line, readErr := r.ReadBytes('\n')
		if _, err := w.Write(rewriteRolloutLine(line, old, now)); err != nil {
			return err
		}
		if errors.Is(readErr, io.EOF) {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
}

// folderRecords are the records Codex takes a conversation's folder from.
var folderRecords = [][]byte{[]byte(`"session_meta"`), []byte(`"turn_context"`), []byte(`"thread_settings_applied"`)}

func rewriteRolloutLine(line []byte, old, now string) []byte {
	if old == "" || !slices.ContainsFunc(folderRecords, func(kind []byte) bool { return bytes.Contains(line, kind) }) {
		return line
	}
	var record struct {
		Type    string `json:"type"`
		Payload struct {
			Type string `json:"type"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &record) != nil {
		return line
	}
	switch record.Type {
	case "session_meta", "turn_context":
	case "event_msg":
		if record.Payload.Type != "thread_settings_applied" {
			return line
		}
	default:
		return line
	}
	in := json.NewDecoder(bytes.NewReader(line))
	in.UseNumber()
	var whole any
	if in.Decode(&whole) != nil {
		return line
	}
	out, err := json.Marshal(moveFolder(whole, old, now))
	if err != nil {
		return line
	}
	return append(out, '\n')
}

// moveFolder returns value with every path in or at old moved to now.
func moveFolder(value any, old, now string) any {
	switch v := value.(type) {
	case map[string]any:
		for key, inner := range v {
			v[key] = moveFolder(inner, old, now)
		}
	case []any:
		for i, inner := range v {
			v[i] = moveFolder(inner, old, now)
		}
	case string:
		if v == old || strings.HasPrefix(v, old+string(filepath.Separator)) {
			return now + v[len(old):]
		}
	}
	return value
}
