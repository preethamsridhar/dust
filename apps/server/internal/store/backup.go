package store

// Backup writes a consistent copy of the whole database to path, which must not exist, while Dust
// keeps running (SQLite's VACUUM INTO: a self-contained file, no -wal beside it).
func (s *Store) Backup(path string) error {
	_, err := s.DB.ExecContext(bg, "VACUUM INTO ?", path)
	return err
}
