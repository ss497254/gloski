package jobs

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// Job output lives in plain files, one per job, so the master database holds
// only job state. A file's byte offsets are the offsets the log API serves.

// logPath returns the output file for a job. Job IDs are master-generated
// UUIDs; filepath.Base keeps a bad ID from escaping the directory anyway.
func (s *Store) logPath(id string) string {
	return filepath.Join(s.logDir, filepath.Base(id)+".log")
}

// writeLogAt writes chunk at offset. Writing at the offset recorded in the
// job row, not at the end of the file, means bytes left by a write whose row
// update never committed are simply overwritten.
func (s *Store) writeLogAt(id string, offset int64, chunk []byte) error {
	file, err := os.OpenFile(s.logPath(id), os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	if _, err := file.WriteAt(chunk, offset); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}

// readLogRange returns the bytes in [start, end) of a job's output. A missing
// file reads as empty: the job has no stored output.
func (s *Store) readLogRange(id string, start, end int64) ([]byte, error) {
	if end <= start {
		return nil, nil
	}
	file, err := os.Open(s.logPath(id))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	defer file.Close()
	buf := make([]byte, end-start)
	n, err := file.ReadAt(buf, start)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return buf[:n], nil
}

// removeLogs deletes the output files of the given jobs. A file that is
// already gone is not an error.
func (s *Store) removeLogs(ids []string) error {
	var first error
	for _, id := range ids {
		if err := os.Remove(s.logPath(id)); err != nil && !errors.Is(err, fs.ErrNotExist) && first == nil {
			first = err
		}
	}
	return first
}
