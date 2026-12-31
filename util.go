package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Git hooks can export repository paths. Commands resolve them from their own checkout.
func gitCheckoutEnv(env []string) []string {
	return slices.DeleteFunc(env, func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		switch name {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_IMPLICIT_WORK_TREE",
			"GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES",
			"GIT_GRAFT_FILE", "GIT_SHALLOW_FILE":
			return true
		default:
			return false
		}
	})
}

var errEmptyScanDirectory = errors.New("directory and its environment variables must not be empty")

func defaultReposDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}

	absolute, err := filepath.Abs(filepath.Join(home, "repos"))
	if err != nil {
		return "", fmt.Errorf("resolve default repository directory: %w", err)
	}

	return absolute, nil
}

func resolveScanDirectory(dir string) (string, error) {
	emptyVariable := false

	// A quoted directory name can contain literal dollar signs. Only expand
	// variables when the supplied path does not already exist.
	if strings.Contains(dir, "$") {
		_, err := os.Lstat(dir)
		if os.IsNotExist(err) {
			dir = os.Expand(dir, func(name string) string {
				value := os.Getenv(name)
				if value == "" {
					emptyVariable = true
				}

				return value
			})
		}
	}

	if dir == "" || emptyVariable {
		return "", errEmptyScanDirectory
	}

	absolute, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("resolve absolute path: %w", err)
	}

	return absolute, nil
}

// findGitRepos recursively discovers repositories without entering their Git metadata.
func findGitRepos(ctx context.Context, searchDir string) ([]string, error) {
	err := ctx.Err()
	if err != nil {
		return nil, fmt.Errorf("scan repositories: %w", err)
	}

	entries, err := os.ReadDir(searchDir)
	if err != nil {
		return nil, fmt.Errorf("error reading directory %s: %w", searchDir, err)
	}

	repos := make([]string, 0)

	for _, entry := range entries {
		if entry.Name() == ".git" {
			mode := entry.Type()
			if mode&os.ModeSymlink != 0 {
				info, statErr := os.Stat(filepath.Join(searchDir, entry.Name()))
				if statErr != nil {
					continue
				}

				mode = info.Mode()
			}

			if mode.IsDir() || mode.IsRegular() {
				repos = append(repos, searchDir)
			}

			continue
		}

		if !entry.IsDir() {
			continue
		}

		fullPath := filepath.Join(searchDir, entry.Name())

		subRepos, err := findGitRepos(ctx, fullPath)
		if err != nil {
			return nil, err
		}

		repos = append(repos, subRepos...)
	}

	return repos, nil
}

const commandOutputLimit = 16384

// Keep the buffer private: promoted ReadFrom and WriteString methods would bypass Write.
type commandBuffer struct {
	data      bytes.Buffer
	truncated bool
}

func (buffer *commandBuffer) Len() int {
	return buffer.data.Len()
}

func (buffer *commandBuffer) String() string {
	return buffer.data.String()
}

func (buffer *commandBuffer) Write(data []byte) (int, error) {
	size := len(data)

	remaining := commandOutputLimit - buffer.Len()
	if size > remaining {
		buffer.truncated = true
	}

	if remaining > 0 {
		_, _ = buffer.data.Write(data[:min(remaining, size)])
	}

	return size, nil
}
