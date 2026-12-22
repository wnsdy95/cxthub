package store

import "sync"

// fsKeyedLocks holds one lock for each key. The keys begin with the data
// folder, because several FSStore values may open the same one, and tests
// open many.
type fsKeyedLocks struct{ locks sync.Map }

func (k *fsKeyedLocks) lock(key string) *sync.Mutex {
	lock, _ := k.locks.LoadOrStore(key, &sync.Mutex{})
	return lock.(*sync.Mutex)
}
