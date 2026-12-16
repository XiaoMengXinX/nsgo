package vkgpu

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo/internal/driver"
)

const (
	vkDiskCacheMaxFiles = 256
	vkDiskCacheMaxBytes = 256 << 20 // 256 MiB
)

// diskPipelineCache persists VkPipelineCache blobs under os.UserCacheDir()/nsgo/vk-pipeline-cache
// keyed by device identity (vendorID, deviceID, driverVersion, pipelineCacheUUID) and shader hash.
type diskPipelineCache struct {
	mu      sync.Mutex
	dir     string
	driverH string
}

var _ driver.GPUPipelineBlobCache = (*diskPipelineCache)(nil)

func newDefaultDiskPipelineCache(vendorID, deviceID, driverVersion uint32, uuid [16]byte) *diskPipelineCache {
	base, err := os.UserCacheDir()
	if err != nil || base == "" {
		return nil
	}
	dir := filepath.Join(base, "nsgo", "vk-pipeline-cache")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil
	}
	h := sha256.New()
	_, _ = h.Write([]byte("nsgo-vk-pipecache-v1\x00"))
	var hdr [12]byte
	binary.LittleEndian.PutUint32(hdr[0:], vendorID)
	binary.LittleEndian.PutUint32(hdr[4:], deviceID)
	binary.LittleEndian.PutUint32(hdr[8:], driverVersion)
	_, _ = h.Write(hdr[:])
	_, _ = h.Write(uuid[:])
	return &diskPipelineCache{
		dir:     dir,
		driverH: hex.EncodeToString(h.Sum(nil))[:16],
	}
}

func (c *diskPipelineCache) path(key, backend string) string {
	h := sha256.New()
	_, _ = h.Write([]byte(c.driverH))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(backend))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(key))
	return filepath.Join(c.dir, c.driverH+"-"+hex.EncodeToString(h.Sum(nil))[:32]+".bin")
}

func (c *diskPipelineCache) GetBackendBlob(key, backend string) ([]byte, bool) {
	if c == nil || key == "" || backend == "" {
		return nil, false
	}
	b, err := os.ReadFile(c.path(key, backend))
	if err != nil || len(b) == 0 {
		return nil, false
	}
	return b, true
}

func (c *diskPipelineCache) PutBackendBlob(key, backend string, data []byte) error {
	if c == nil || key == "" || backend == "" || len(data) == 0 {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	dst := c.path(key, backend)
	tmp, err := os.CreateTemp(c.dir, "vkpipe-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, dst); err != nil {
		_ = os.Remove(dst)
		if err2 := os.Rename(tmpName, dst); err2 != nil {
			_ = os.Remove(tmpName)
			return err2
		}
	}
	c.pruneLocked()
	return nil
}

func (c *diskPipelineCache) pruneLocked() {
	entries, err := os.ReadDir(c.dir)
	if err != nil {
		return
	}
	type item struct {
		path  string
		size  int64
		mtime int64
	}
	var items []item
	var total int64
	for _, de := range entries {
		if de.IsDir() || !strings.HasSuffix(de.Name(), ".bin") {
			continue
		}
		info, err := de.Info()
		if err != nil {
			continue
		}
		items = append(items, item{
			path:  filepath.Join(c.dir, de.Name()),
			size:  info.Size(),
			mtime: info.ModTime().UnixNano(),
		})
		total += info.Size()
	}
	if len(items) <= vkDiskCacheMaxFiles && total <= vkDiskCacheMaxBytes {
		return
	}
	sort.Slice(items, func(i, j int) bool { return items[i].mtime < items[j].mtime })
	for len(items) > vkDiskCacheMaxFiles || total > vkDiskCacheMaxBytes {
		_ = os.Remove(items[0].path)
		total -= items[0].size
		items = items[1:]
	}
}

func spirvCacheKey(words []uint32, entry string, precise bool) string {
	h := sha256.New()
	_, _ = h.Write([]byte("spv14\x00"))
	_, _ = h.Write([]byte(entry))
	if precise {
		_, _ = h.Write([]byte{1})
	} else {
		_, _ = h.Write([]byte{0})
	}
	var wbuf [4]byte
	for _, w := range words {
		binary.LittleEndian.PutUint32(wbuf[:], w)
		_, _ = h.Write(wbuf[:])
	}
	return hex.EncodeToString(h.Sum(nil))
}
