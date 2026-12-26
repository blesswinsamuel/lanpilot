package policy

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

func (m *Manager) StartWatcher(ctx context.Context) error {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return fmt.Errorf("create watcher: %w", err)
	}

	dir := filepath.Dir(m.devicesPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		_ = watcher.Close()
		return fmt.Errorf("mkdir %s: %w", dir, err)
	}

	if err := watcher.Add(dir); err != nil {
		_ = watcher.Close()
		return fmt.Errorf("watch %s: %w", dir, err)
	}

	go func() {
		defer watcher.Close()
		var debounceTimer *time.Timer
		var debounceMu sync.Mutex
		defer func() {
			debounceMu.Lock()
			if debounceTimer != nil {
				debounceTimer.Stop()
			}
			debounceMu.Unlock()
		}()

		triggerReload := func() {
			debounceMu.Lock()
			defer debounceMu.Unlock()
			if debounceTimer != nil {
				debounceTimer.Stop()
			}
			debounceTimer = time.AfterFunc(200*time.Millisecond, func() {
				if ctx.Err() != nil {
					return
				}
				info, err := os.Stat(m.devicesPath)
				if err != nil {
					return
				}
				m.mu.RLock()
				unchanged := !info.ModTime().After(m.lastExternalModTime) && info.Size() == m.lastExternalSize
				m.mu.RUnlock()
				if unchanged {
					return
				}

				slog.Info("detected external change to devices config", "path", m.devicesPath)
				if err := m.Load(); err != nil {
					slog.Warn("failed reloading devices config", "path", m.devicesPath, "err", err)
					return
				}
				if err := m.ApplyRuntimeChanges(); err != nil {
					slog.Warn("reload after external edit failed", "err", err)
				}
			})
		}

		for {
			select {
			case <-ctx.Done():
				return
			case event, ok := <-watcher.Events:
				if !ok {
					return
				}
				if filepath.Clean(event.Name) == filepath.Clean(m.devicesPath) {
					if event.Op&(fsnotify.Write|fsnotify.Create|fsnotify.Rename) != 0 {
						triggerReload()
					}
				}
			case err, ok := <-watcher.Errors:
				if !ok {
					return
				}
				slog.Warn("file watcher error", "err", err)
			}
		}
	}()

	slog.Info("file watcher active", "path", m.devicesPath)
	return nil
}
