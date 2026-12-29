package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/recurser/bossalib/contract/plugin/claudetranscript"
	bossanovav1 "github.com/recurser/bossalib/gen/bossanova/v1"
)

// ExportConversation names the chat's transcript, and what Claude Code keeps in
// the folder beside it: its subagents' transcripts and large tool results.
func (s *Server) ExportConversation(_ context.Context, req *bossanovav1.ExportConversationRequest) (*bossanovav1.ExportConversationResponse, error) {
	path, err := transcriptPath(req.GetWorkDir(), req.GetAgentSessionId())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	resp := &bossanovav1.ExportConversationResponse{}
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return resp, nil
	}
	project := filepath.Dir(path)
	add := func(file string) error {
		name, err := filepath.Rel(project, file)
		if err != nil {
			return err
		}
		resp.Files = append(resp.Files, &bossanovav1.ConversationFile{Name: filepath.ToSlash(name), Path: file})
		return nil
	}
	if err := add(path); err != nil {
		return nil, err
	}
	err = filepath.WalkDir(filepath.Join(project, req.GetAgentSessionId()), func(file string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		return add(file)
	})
	if err != nil {
		return nil, fmt.Errorf("list the conversation's files: %w", err)
	}
	return resp, nil
}

// ImportConversation files the conversation under work_dir's project, where
// `claude --resume` run in it looks.
func (s *Server) ImportConversation(_ context.Context, req *bossanovav1.ImportConversationRequest) (*bossanovav1.ImportConversationResponse, error) {
	id := req.GetAgentSessionId()
	if _, err := transcriptPath(req.GetWorkDir(), id); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	transcript := filepath.Join(req.GetDirectory(), id+".jsonl")
	if _, err := os.Stat(transcript); errors.Is(err, fs.ErrNotExist) {
		return &bossanovav1.ImportConversationResponse{}, nil
	}
	root, err := claudeProjectsRoot()
	if err != nil {
		return nil, err
	}
	project := filepath.Join(root, claudetranscript.ProjectKeys(req.GetWorkDir())[0])
	beside := filepath.Join(req.GetDirectory(), id)
	err = filepath.WalkDir(beside, func(file string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		rel, err := filepath.Rel(req.GetDirectory(), file)
		if err != nil {
			return err
		}
		return copyConversationFile(file, filepath.Join(project, rel))
	})
	if err != nil {
		return nil, fmt.Errorf("import the conversation's files: %w", err)
	}
	// Last, as its presence is what makes the conversation exist.
	if err := copyConversationFile(transcript, filepath.Join(project, id+".jsonl")); err != nil {
		return nil, fmt.Errorf("import the transcript: %w", err)
	}
	return &bossanovav1.ImportConversationResponse{IsImported: true}, nil
}

// copyConversationFile replaces to with a copy of from in one step.
func copyConversationFile(from, to string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	in, err := os.Open(from) // #nosec G304 -- a file the daemon placed for this import
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.CreateTemp(filepath.Dir(to), ".import-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(out.Name()) }()
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Rename(out.Name(), to)
}
