// Package storage owns the Qt client's data directory for the Go side: it finds it as Qt's Bootstrap does, takes
// Qt's exclusive ".lock" before any write, inventories and checks the data read-only, takes WAL-aware snapshots,
// writes several files through a journal with a commit point, and reads and writes THRN v1/v2 archives.
//
// The rules (issue #299): Go writes nothing without the lock; a preflight writes nothing at all; data Go does not
// understand is preserved; a return to Qt never rolls back to an older snapshot on its own.
package storage
