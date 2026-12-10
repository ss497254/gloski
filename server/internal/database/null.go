package database

// NullIfEmpty returns nil for an empty string, so SQLite stores NULL instead
// of an empty value. Optional text columns use it on the write path for
// fields that mean "unset" when empty.
func NullIfEmpty(value string) interface{} {
	if value == "" {
		return nil
	}
	return value
}
