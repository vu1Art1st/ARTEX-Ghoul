package tunnel

import "os"

// writeFileMode writes content to path with the given permissions (test helper).
func writeFileMode(path, content string, mode os.FileMode) error {
	return os.WriteFile(path, []byte(content), mode)
}
