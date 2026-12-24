package hook

import (
	"errors"
	"path/filepath"
	"time"
)

// lockWait is how long a hook waits for its turn. Claude Code stops the hooks
// after 10 seconds.
var lockWait = 4 * time.Second

var errBusy = errors.New("another hook has its turn")

// lock gives this hook its turn with the cache, so that chats that stop at
// the same moment do not overwrite each other's marks. The system ends the
// turn when the process ends, however it ends. ok is false when the turn did
// not come in time. Where locks do not work, every hook gets its turn.
func lock(root string) (unlock func(), ok bool) {
	unlock = func() {}
	if makeCacheDir(root) != nil {
		return unlock, true // saveCache reports it
	}
	path := filepath.Join(root, cacheDir, "lock")
	for end := time.Now().Add(lockWait); ; time.Sleep(10 * time.Millisecond) {
		release, err := tryLock(path)
		switch {
		case err == nil:
			return release, true
		case err != errBusy:
			return unlock, true
		case time.Now().After(end):
			return unlock, false
		}
	}
}
