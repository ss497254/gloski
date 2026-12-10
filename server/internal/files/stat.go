package files

import "os"

// GetFileInfo returns the resolved absolute path and file info. It is used by
// the agent's transfer and stat code, which needs the real path.
func (s *Service) GetFileInfo(path string) (string, os.FileInfo, error) {
	absPath, err := s.validatePath(path)
	if err != nil {
		return "", nil, err
	}

	info, err := os.Stat(absPath)
	if err != nil {
		return "", nil, err
	}

	return absPath, info, nil
}
