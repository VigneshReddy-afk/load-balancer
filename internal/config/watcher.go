// Package config — hot-reload support via fsnotify.
//
// Watch starts a goroutine that monitors tiding.yaml for writes.
// When a valid change is detected, the OnChange callback fires with
// the freshly parsed config so the caller can apply diffs at runtime.
package config

import (
	"log/slog"
	"time"

	"github.com/fsnotify/fsnotify"
)

// OnChange is the callback type invoked after a successful config reload.
// Implementors should apply only the fields they can change at runtime
// and log a message for fields that require a restart.
type OnChange func(newCfg *Config)

// Watch monitors cfgPath with fsnotify and calls onChange whenever the file
// is written and the new content parses successfully.
//
// A 200 ms debounce prevents double-fires from editors that write the file
// in two passes (common with vim, VS Code "safe write", etc.).
//
// Watch returns an error only if the watcher itself cannot be created or the
// file cannot be added to it. Once running, errors are logged but not fatal.
func Watch(cfgPath string, onChange OnChange) error {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	if err := w.Add(cfgPath); err != nil {
		w.Close()
		return err
	}

	go func() {
		defer w.Close()

		var debounce <-chan time.Time

		for {
			select {
			case event, ok := <-w.Events:
				if !ok {
					return // watcher closed
				}
				if event.Has(fsnotify.Write) || event.Has(fsnotify.Create) {
					// Arm a 200 ms debounce timer; reset it on rapid saves.
					debounce = time.After(200 * time.Millisecond)
				}

			case <-debounce:
				cfg, err := Load(cfgPath)
				if err != nil {
					slog.Warn("config reload skipped — parse error (keeping current config)",
						"file", cfgPath, "err", err)
					continue
				}
				slog.Info("config reloaded", "file", cfgPath)
				onChange(cfg)

			case err, ok := <-w.Errors:
				if !ok {
					return
				}
				slog.Warn("config watcher error", "err", err)
			}
		}
	}()

	return nil
}
