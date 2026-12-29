package suggest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/cockroachdb/errors"

	"github.com/smykla-skalski/klaudiush/internal/filelock"
	"github.com/smykla-skalski/klaudiush/internal/xdg"
)

const (
	registryName    = "rules_files.json"
	registryLock    = ".lock"
	registryTimeout = 250 * time.Millisecond
	registryDirMode = 0o700
	registryMode    = 0o600
)

// registryPath names the record of the rules files written on this machine.
func registryPath() string {
	return filepath.Join(xdg.StateDir(), registryName)
}

// readRegistry maps each recorded file to the hash klaudiush wrote into it.
func readRegistry() (map[string]string, error) {
	records := map[string]string{}

	content, err := os.ReadFile(registryPath())

	switch {
	case errors.Is(err, os.ErrNotExist) || (err == nil && len(content) == 0):
		return records, nil
	case err != nil:
		return nil, errors.Wrap(err, "reading the rules file record")
	}

	if err := json.Unmarshal(content, &records); err != nil {
		return nil, errors.Wrap(err, "parsing the rules file record")
	}

	return records, nil
}

// Register records that the generated file at path was written on this
// machine, which lets hooks refresh it.
func Register(path string) error {
	resolved, err := resolveAbs(path)
	if err != nil {
		return err
	}

	content, err := readTarget(resolved)
	if err != nil {
		return err
	}

	match := hashRegex.FindStringSubmatch(content)
	if len(match) < hashSubmatchMinCount {
		return errors.Newf("%s has no klaudiush hash", path)
	}

	record := registryPath()
	if err = os.MkdirAll(filepath.Dir(record), registryDirMode); err != nil {
		return errors.Wrap(err, "creating the state directory")
	}

	lock, err := filelock.Acquire(record+registryLock, registryTimeout)
	if err != nil {
		return errors.Wrap(err, "locking the rules file record")
	}

	defer func() { _ = lock.Release() }()

	records, err := readRegistry()
	if err != nil {
		return err
	}

	records[resolved] = match[hashSubmatchValueIdx]

	encoded, err := json.Marshal(records)
	if err != nil {
		return errors.Wrap(err, "encoding the rules file record")
	}

	if _, err := os.Stat(record); errors.Is(err, os.ErrNotExist) {
		if err := os.WriteFile(record, nil, registryMode); err != nil {
			return errors.Wrap(err, "creating the rules file record")
		}
	}

	return (&Generator{}).WriteFile(record, string(encoded))
}
