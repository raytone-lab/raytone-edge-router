package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"time"
)

type snapshot struct {
	exists bool
	mode   os.FileMode
	data   []byte
}
type edit struct {
	path string
	old  snapshot
	data []byte
	mode os.FileMode
}

const maxFile = 16 << 20

func safePath(path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return issue("路径必须是规范的绝对路径", "Path must be a canonical absolute path")
	}
	for p := path; ; p = filepath.Dir(p) {
		st, err := os.Lstat(p)
		if err == nil && st.Mode()&os.ModeSymlink != 0 {
			return issue("检测到符号链接，已跳过", "Skipped a symbolic link.")
		}
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if filepath.Dir(p) == p {
			return nil
		}
	}
}

func inspect(path string) (snapshot, error) {
	if err := safePath(path); err != nil {
		return snapshot{}, err
	}
	st, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return snapshot{}, nil
	}
	if err != nil {
		return snapshot{}, err
	}
	if !st.Mode().IsRegular() || st.Size() > maxFile {
		return snapshot{}, issue("文件类型或大小不支持", "File type or size is unsupported")
	}
	f, err := os.Open(path)
	if err != nil {
		return snapshot{}, err
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(st, actual) {
		return snapshot{}, issue("文件已变化", "File has changed")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err != nil || len(data) > maxFile {
		return snapshot{}, issue("无法安全读取文件", "Unable to read file safely")
	}
	return snapshot{true, st.Mode().Perm(), data}, nil
}

func (e edit) changed() bool {
	return !e.old.exists || !bytes.Equal(e.old.data, e.data) || (runtime.GOOS != "windows" && e.old.mode != e.mode)
}
func (e edit) verify() error {
	current, err := inspect(e.path)
	if err != nil {
		return err
	}
	if current.exists != e.old.exists || current.mode != e.old.mode || !bytes.Equal(current.data, e.old.data) {
		return issue("文件已被修改，已跳过", "Skipped the file because it has changed.")
	}
	return nil
}

func writeAtomic(path string, data []byte, mode os.FileMode) error {
	if len(data) > maxFile {
		return issue("配置文件过大", "Config file is too large")
	}
	if err := safePath(path); err != nil {
		return err
	}
	parent := filepath.Dir(path)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return err
	}
	if err := safePath(parent); err != nil {
		return err
	}
	f, err := os.CreateTemp(parent, ".raytone-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Chmod(mode.Perm())
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := safePath(path); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

type record struct {
	Path         string `json:"path"`
	Existed      *bool  `json:"existed"`
	Mode         uint32 `json:"mode"`
	Backup       string `json:"backup"`
	OriginalHash string `json:"originalHash"`
	WrittenHash  string `json:"writtenHash"`
}
type manifest struct {
	Version int      `json:"version"`
	Entries []record `json:"entries"`
}
type batch struct {
	root, dir string
	index     manifest
}

func checksum(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}
func (b *batch) start() error {
	if b.dir != "" {
		return nil
	}
	if err := safePath(b.root); err != nil {
		return err
	}
	if err := os.MkdirAll(b.root, 0700); err != nil {
		return err
	}
	var suffix [8]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return err
	}
	folder := filepath.Join(b.root, time.Now().UTC().Format("20060102T150405Z-")+hex.EncodeToString(suffix[:]))
	if err := os.Mkdir(folder, 0700); err != nil {
		return err
	}
	b.dir = folder
	b.index.Version = 2
	return nil
}

func (b *batch) save() error {
	data, err := json.MarshalIndent(b.index, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(b.dir, "manifest.json"), data, 0600)
}

func (b *batch) apply(e edit) error {
	if !e.changed() {
		return e.verify()
	}
	if err := e.verify(); err != nil {
		return err
	}
	if err := b.start(); err != nil {
		return err
	}
	n := len(b.index.Entries)
	r := record{Path: e.path, Existed: &e.old.exists, Mode: uint32(e.old.mode), WrittenHash: checksum(e.data)}
	if e.old.exists {
		r.Backup = "files/" + strconv.Itoa(n)
		r.OriginalHash = checksum(e.old.data)
		if err := writeAtomic(filepath.Join(b.dir, r.Backup), e.old.data, 0600); err != nil {
			return err
		}
	}
	b.index.Entries = append(b.index.Entries, r)
	if err := b.save(); err != nil {
		b.index.Entries = b.index.Entries[:n]
		return err
	}
	err := e.verify()
	if err == nil {
		err = writeAtomic(e.path, e.data, e.mode)
	}
	if err != nil {
		b.index.Entries = b.index.Entries[:n]
		return errors.Join(err, b.save())
	}
	return nil
}

func readBackup(root, dir string) (string, manifest, error) {
	abs, err := filepath.Abs(dir)
	if err != nil || filepath.Dir(abs) != root || abs == root {
		return "", manifest{}, issue("备份目录不在允许范围内", "Backup directory is outside the allowed location")
	}
	raw, err := inspect(filepath.Join(abs, "manifest.json"))
	var m manifest
	if err != nil || !raw.exists || json.Unmarshal(raw.data, &m) != nil || m.Version != 2 || len(m.Entries) == 0 || len(m.Entries) > 64 {
		return "", manifest{}, issue("备份清单无效", "Backup manifest is invalid")
	}
	return abs, m, nil
}

func restore(root, dir string, allowed map[string]bool) (int, error) {
	abs, m, err := readBackup(root, dir)
	if err != nil {
		return 0, err
	}
	linked := false
	for _, r := range m.Entries {
		switch filepath.Base(r.Path) {
		case "raytone-edge.models.json", "raytone-edge.config.toml", "config.toml", "original.config.toml", "raytone-original.models.json":
			linked = true
		}
	}
	if linked {
		if _, err := restoreFiles(abs, m, allowed, true, false); err != nil {
			return 0, wrapIssue("为保留 Codex 引用的文件，本批次未恢复。", "Batch not restored to preserve files referenced by Codex. ", err)
		}
	}
	return restoreFiles(abs, m, allowed, false, linked)
}

type restoreOutcome struct {
	path   string
	status string
	reason error
}

func restoreFiles(abs string, m manifest, allowed map[string]bool, validateOnly, linked bool) (int, error) {
	_, count, err := restoreFilesOutcomes(abs, m, allowed, validateOnly, linked)
	return count, err
}

func restoreFilesOutcomes(abs string, m manifest, allowed map[string]bool, validateOnly, linked bool) ([]restoreOutcome, int, error) {
	seen := map[string]bool{}
	var outcomes []restoreOutcome
	var problems []error
	count := 0
	for i := len(m.Entries) - 1; i >= 0; i-- {
		r := m.Entries[i]
		out := restoreOutcome{path: r.Path}
		fail := func(err error) {
			out.status = "失败"
			out.reason = err
			problems = append(problems, err)
			outcomes = append(outcomes, out)
		}
		if linked && len(problems) != 0 {
			out.status = "已跳过"
			out.reason = issue("前一项恢复失败，未继续执行", "Stopped after a previous restore failed")
			outcomes = append(outcomes, out)
			continue
		}
		if !allowed[r.Path] || seen[r.Path] || r.Existed == nil || len(r.WrittenHash) != 64 {
			fail(issue("备份含无效或重复目标", "Backup contains invalid or duplicate targets"))
			continue
		}
		seen[r.Path] = true
		current, err := inspect(r.Path)
		if err != nil {
			fail(err)
			continue
		}
		if !current.exists && !*r.Existed {
			out.status = "无需修改"
			out.reason = issue("新增文件已不存在", "The new file is already absent")
			outcomes = append(outcomes, out)
			continue
		}
		if !current.exists || checksum(current.data) != r.WrittenHash {
			fail(issue(fmt.Sprintf("文件缺失或后来已修改，跳过 %s", r.Path), fmt.Sprintf("Skipped a missing or modified file %s", r.Path)))
			continue
		}
		if *r.Existed {
			rel := "files/" + strconv.Itoa(i)
			if filepath.ToSlash(r.Backup) != rel {
				fail(issue("无效的备份路径", "Invalid backup path"))
				continue
			}
			original, readErr := inspect(filepath.Join(abs, rel))
			if readErr != nil || !original.exists || checksum(original.data) != r.OriginalHash {
				fail(issue("备份文件校验失败", "Backup file verification failed"))
				continue
			}
			if !validateOnly {
				err = writeAtomic(r.Path, original.data, os.FileMode(r.Mode)&0777)
			}
		} else if !validateOnly {
			err = os.Remove(r.Path)
		}
		if err != nil {
			fail(err)
			continue
		}
		count++
		if *r.Existed {
			out.status = "恢复原文件"
			if !validateOnly {
				out.status = "已还原"
			}
		} else {
			out.status = "移除新增文件"
			if !validateOnly {
				out.status = "已移除"
			}
		}
		outcomes = append(outcomes, out)
	}
	return outcomes, count, errors.Join(problems...)
}
