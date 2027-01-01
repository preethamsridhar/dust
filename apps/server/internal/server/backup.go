package server

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
)

// backupRoutes: GET /backup downloads a consistent copy of the whole database while Dust runs (the
// CLI's dust backup). Admins only: it holds every table and saved key.
func (a *app) backupRoutes(api func(string, Handler)) {
	api("GET /backup", func(w http.ResponseWriter, r *http.Request) error {
		dir, err := os.MkdirTemp("", "dust-backup-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		path := filepath.Join(dir, "dust.db")
		if err := a.Store.Backup(path); err != nil {
			return err
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		if fi, err := f.Stat(); err == nil {
			w.Header().Set("Content-Length", strconv.FormatInt(fi.Size(), 10))
		}
		w.Header().Set("Content-Type", "application/vnd.sqlite3")
		w.Header().Set("Content-Disposition", `attachment; filename="dust-backup-`+a.now().UTC().Format("20060102-150405")+`.db"`)
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(200)
		_, err = io.Copy(w, f)
		return err
	})
}
