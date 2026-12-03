package storage

import (
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sync"
	"syscall"
)

type Manager struct {
	DataDir   string
	MaxUpload int64
	Quota     int64
	MinFree   int64

	mu       sync.Mutex
	reserved int64
	slots    chan struct{}
	lock     *os.File
}

func New(
	dataDir string,
	maxUpload int64,
	quota int64,
	minFree int64,
	concurrent int,
) (*Manager, error) {
	if maxUpload <= 0 ||
		quota < maxUpload ||
		minFree < 0 ||
		concurrent < 1 ||
		concurrent > 16 {
		return nil, fmt.Errorf("invalid storage configuration")
	}

	for _, dir := range []string{"mods", "uploads"} {
		if err := os.MkdirAll(
			filepath.Join(dataDir, dir), 0750,
		); err != nil {
			return nil, err
		}
	}

	return &Manager{
		DataDir:   dataDir,
		MaxUpload: maxUpload,
		Quota:     quota,
		MinFree:   minFree,
		slots:     make(chan struct{}, concurrent),
	}, nil
}

func (m *Manager) UsedBytes() (int64, error) {
	var total int64

	for _, dir := range []string{"mods", "uploads", "quarantine"} {
		err := filepath.WalkDir(
			filepath.Join(m.DataDir, dir),
			func(p string, d fs.DirEntry, err error) error {
				if err != nil {
					if dir == "quarantine" && p == filepath.Join(m.DataDir, dir) && os.IsNotExist(err) {
						return nil
					}
					return err
				}

				if d.Type().IsRegular() {
					info, err := d.Info()
					if err != nil {
						return err
					}

					total += info.Size()
				}

				return nil
			},
		)

		if err != nil {
			return 0, err
		}
	}

	return total, nil
}

func (m *Manager) FreeBytes() (int64, error) {
	var stat syscall.Statfs_t

	if err := syscall.Statfs(m.DataDir, &stat); err != nil {
		return 0, err
	}

	return int64(stat.Bavail) * int64(stat.Bsize), nil
}

func (m *Manager) Reserve(size int64) (func(), error) {
	return m.ReserveWithAttachment(size, 0)
}

func (m *Manager) ReserveWithAttachment(size, attachment int64) (func(), error) {
	if size <= 0 || size > m.MaxUpload || attachment < 0 || attachment > math.MaxInt64-size {
		return nil, fmt.Errorf("invalid upload size")
	}

	size += attachment

	select {
	case m.slots <- struct{}{}:
	default:
		return nil, fmt.Errorf("too many active uploads")
	}

	m.mu.Lock()

	success := false

	defer func() {
		m.mu.Unlock()

		if !success {
			<-m.slots
		}
	}()

	used, err := m.UsedBytes()
	if err != nil {
		return nil, err
	}

	free, err := m.FreeBytes()
	if err != nil {
		return nil, err
	}

	if size > m.Quota-used-m.reserved {
		return nil, fmt.Errorf("repository storage quota exceeded")
	}

	if size > free-m.MinFree-m.reserved {
		return nil, fmt.Errorf("insufficient free disk space")
	}

	m.reserved += size
	success = true

	var once sync.Once

	release := func() {
		once.Do(func() {
			m.mu.Lock()
			m.reserved -= size
			m.mu.Unlock()

			<-m.slots
		})
	}

	return release, nil
}
