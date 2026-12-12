package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
)

// Read-only access to a Git repository. Only plumbing commands that never write
// are used: rev-parse, rev-list, diff-tree, ls-tree and cat-file.

// gitOutput runs `git -C repo args...` and returns its standard output.
func gitOutput(repo string, args ...string) ([]byte, error) {
	cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// resolveCommit resolves a revision to a full commit hash.
func resolveCommit(repo, rev string) (string, error) {
	out, err := gitOutput(repo, "rev-parse", "--verify", rev+"^{commit}")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// commitDate returns the committer date (strict ISO 8601) of a commit.
func commitDate(repo, commit string) (string, error) {
	out, err := gitOutput(repo, "show", "-s", "--format=%cI", commit)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// firstParentHistory lists the commits reachable from head along first parents, oldest first.
func firstParentHistory(repo, head string) ([]string, error) {
	out, err := gitOutput(repo, "rev-list", "--first-parent", "--reverse", head)
	if err != nil {
		return nil, err
	}
	return strings.Fields(string(out)), nil
}

// TreeEntry is one blob of a tree.
type TreeEntry struct {
	Path string
	Blob string
}

func isBlobMode(mode string) bool { return mode == "100644" || mode == "100755" }

// listTree lists the regular files (blobs; no symlinks or submodules) of a commit.
func listTree(repo, commit string) ([]TreeEntry, error) {
	out, err := gitOutput(repo, "ls-tree", "-r", "-z", commit)
	if err != nil {
		return nil, err
	}
	var entries []TreeEntry
	for _, rec := range bytes.Split(out, []byte{0}) {
		if len(rec) == 0 {
			continue
		}
		meta, path, ok := bytes.Cut(rec, []byte{'\t'})
		if !ok {
			return nil, fmt.Errorf("ls-tree: malformed record %q", rec)
		}
		f := strings.Fields(string(meta)) // mode type sha
		if len(f) != 3 {
			return nil, fmt.Errorf("ls-tree: malformed record %q", rec)
		}
		if f[1] != "blob" || !isBlobMode(f[0]) {
			continue
		}
		entries = append(entries, TreeEntry{Path: string(path), Blob: f[2]})
	}
	return entries, nil
}

// Change is the effect of a commit on one path.
type Change struct {
	Path string
	// Blob is the new blob, or "" when the path no longer holds a regular file.
	Blob string
}

// diffFirstParent lists the changes of commit relative to its first parent.
// A rename or type change is reported as the removal of the old path plus the new state of the new path.
func diffFirstParent(repo, parent, commit string) ([]Change, error) {
	out, err := gitOutput(repo, "diff-tree", "-r", "-z", "--no-commit-id", "-M", "--raw", parent, commit)
	if err != nil {
		return nil, err
	}
	fields := bytes.Split(out, []byte{0})
	var changes []Change
	for i := 0; i < len(fields); {
		meta := string(fields[i])
		i++
		if meta == "" {
			continue
		}
		f := strings.Fields(strings.TrimPrefix(meta, ":")) // oldmode newmode oldsha newsha status
		if len(f) != 5 {
			return nil, fmt.Errorf("diff-tree: malformed record %q", meta)
		}
		newMode, newSHA, status := f[1], f[3], f[4][:1]
		if i >= len(fields) {
			return nil, fmt.Errorf("diff-tree: missing path after %q", meta)
		}
		path := string(fields[i])
		i++
		switch status {
		case "R", "C":
			if i >= len(fields) {
				return nil, fmt.Errorf("diff-tree: missing destination path after %q", meta)
			}
			dst := string(fields[i])
			i++
			if status == "R" {
				changes = append(changes, Change{Path: path})
			}
			path = dst
		}
		c := Change{Path: path}
		if status != "D" && isBlobMode(newMode) {
			c.Blob = newSHA
		}
		changes = append(changes, c)
	}
	return changes, nil
}

// blobReader reads blobs through one long-lived `git cat-file --batch` process.
type blobReader struct {
	cmd *exec.Cmd
	in  io.WriteCloser
	out *bufio.Reader
}

func newBlobReader(repo string) (*blobReader, error) {
	cmd := exec.Command("git", "-C", repo, "cat-file", "--batch")
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &blobReader{cmd: cmd, in: in, out: bufio.NewReaderSize(out, 1<<20)}, nil
}

// read returns the content of the blob with the given object name.
func (r *blobReader) read(sha string) ([]byte, error) {
	if _, err := io.WriteString(r.in, sha+"\n"); err != nil {
		return nil, err
	}
	header, err := r.out.ReadString('\n')
	if err != nil {
		return nil, err
	}
	f := strings.Fields(header) // <sha> <type> <size> or "<name> missing"
	if len(f) != 3 || f[1] != "blob" {
		return nil, fmt.Errorf("cat-file %s: unexpected response %q", sha, strings.TrimSpace(header))
	}
	size, err := strconv.Atoi(f[2])
	if err != nil {
		return nil, err
	}
	buf := make([]byte, size+1) // the content plus a trailing newline
	if _, err := io.ReadFull(r.out, buf); err != nil {
		return nil, err
	}
	return buf[:size], nil
}

func (r *blobReader) close() error {
	_ = r.in.Close()
	return r.cmd.Wait()
}
