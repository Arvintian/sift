// Package object defines the object storage contract for raw uploaded files.
package object

import "io"

// ObjectStore stores raw document files keyed by path.
type ObjectStore interface {
	Put(path string, r io.Reader) (size int64, err error)
	Get(path string) ([]byte, error)
	Delete(path string) error
}
