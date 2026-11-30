package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/kitdine/agent-deck/internal/ingest"
	"github.com/klauspost/compress/zstd"
)

func corpusTranscript(root, path string) bool {
	if strings.HasSuffix(path, ".jsonl") {
		return true
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || !strings.HasPrefix(filepath.ToSlash(rel), ".codex/") || !strings.HasSuffix(path, ".jsonl.zst") {
		return false
	}
	_, err = os.Stat(strings.TrimSuffix(path, ".zst"))
	return errors.Is(err, os.ErrNotExist)
}

func readCorpusSource(path string) ([]byte, error) {
	if !strings.HasSuffix(path, ".jsonl.zst") {
		return os.ReadFile(path)
	}
	reader, closeReader, err := ingest.OpenRolloutContent("codex", path)
	if err != nil {
		return nil, err
	}
	defer closeReader()
	return io.ReadAll(reader)
}

func writeCorpusSource(path string, data []byte) error {
	if !strings.HasSuffix(path, ".jsonl.zst") {
		return os.WriteFile(path, data, 0o600)
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	encoder, err := zstd.NewWriter(file, zstd.WithEncoderConcurrency(1))
	if err != nil {
		return errors.Join(err, file.Close())
	}
	_, err = encoder.Write(data)
	return errors.Join(err, encoder.Close(), file.Close())
}
