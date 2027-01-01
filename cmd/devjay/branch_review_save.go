package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

func saveBranchReviewFile(ctx context.Context, v *GitView, expectedToken, content string) error {
	if v.Review == nil || v.Review.Selected == nil || !v.Review.Selected.Editable || expectedToken == "" || expectedToken != v.Review.Selected.Token {
		return errors.New("Refresh the file before saving.")
	}
	if len(content) > branchReviewFileLimit || !utf8.ValidString(content) || bytes.IndexByte([]byte(content), 0) >= 0 {
		return errors.New("Only UTF-8 text files up to 256 KiB can be saved.")
	}
	if err := branchReviewIdentity(ctx, v); err != nil {
		return err
	}
	common := gitString(ctx, v.root, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if common == "" {
		return errors.New("Could not locate the repository.")
	}
	lock, err := os.OpenFile(filepath.Join(common, "devjay-action.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errors.New("Another DevJay action is running for this repository.")
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	selected := v.Review.Selected
	path := selected.Path
	if !branchReviewSafePath(path) {
		return errors.New("This path cannot be edited safely.")
	}
	if err := branchReviewParentsRegular(v.root, path); err != nil {
		return err
	}
	validate := func() error {
		data, info, err := readBranchReviewWorktree(v.root, path)
		if err != nil || info == nil || !info.Mode().IsRegular() || !os.SameFile(info, selected.info) || branchReviewToken(v, path, data, info.Mode()) != expectedToken {
			return errors.New("This file changed since you opened it. Your draft is kept; copy it before refreshing.")
		}
		return nil
	}
	if err := validate(); err != nil {
		return err
	}
	// Saving replaces the file, which would undo both of these silently.
	if selected.info.Mode().Perm()&0200 == 0 {
		return errors.New("This file is read-only. Change its permissions before saving.")
	}
	if stat, ok := selected.info.Sys().(*syscall.Stat_t); ok && stat.Nlink > 1 {
		return errors.New("This file is hard-linked to another file. Edit it in your editor to keep them together.")
	}
	if err := branchReviewIdentity(ctx, v); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// A confirmed Save is one operation: cancellation cannot interrupt a partial
	// write or turn a completed replacement into an apparent cancellation.
	ctx = context.WithoutCancel(ctx)
	root, err := os.OpenRoot(v.root)
	if err != nil {
		return err
	}
	defer root.Close()
	parent, err := root.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer parent.Close()
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	name := fmt.Sprintf(".devjay-save-%x", nonce)
	tmp, err := parent.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer parent.Remove(name)
	if _, err = tmp.WriteString(content); err == nil {
		err = tmp.Chmod(selected.info.Mode().Perm())
	}
	if err == nil {
		copyExtendedAttributes(filepath.Join(v.root, path), tmp)
	}
	if err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	// The checks that start Git are slow, so the file itself is checked last.
	if err := branchReviewParentsRegular(v.root, path); err != nil {
		return err
	}
	if err := branchReviewIdentity(ctx, v); err != nil {
		return err
	}
	openedParent, parentErr := parent.Stat(".")
	currentParent, currentErr := root.Stat(filepath.Dir(path))
	if parentErr != nil || currentErr != nil || !os.SameFile(openedParent, currentParent) {
		return errors.New("The containing folder changed. Refresh before saving.")
	}
	if err := validate(); err != nil {
		return err
	}
	if err := replaceReviewedFile(parent, name, filepath.Base(path), func() error {
		// The displaced file is now under the temporary name.
		data, info, err := readBranchReviewWorktree(v.root, filepath.Join(filepath.Dir(path), name))
		if err != nil || info == nil || !os.SameFile(info, selected.info) || branchReviewToken(v, path, data, info.Mode()) != expectedToken {
			return errors.New("Another program saved this file at the same moment. Its version was kept, and your draft is kept here; copy it before refreshing.")
		}
		return nil
	}); err != nil {
		return err
	}
	base, ignore := v.Review.BaseRef, v.Review.IgnoreWhitespace
	if err := loadBranchReview(ctx, v, base, ignore); err != nil {
		next := *v.Review
		next.Note = "Saved the file, but the review could not refresh: " + err.Error()
		v.Review = &next
		return nil
	}
	next := *v.Review
	next.Note = "Saved to the working tree. The index and commits were not changed."
	v.Review = &next
	return nil
}

// Even right after a check, an editor can save before the replacement. Exchange
// the two files atomically, then look at what was actually displaced, and
// exchange them back if it was not the version that the user edited.
func replaceReviewedFile(parent *os.Root, temporary, name string, displacedIsExpected func() error) error {
	directory, err := parent.Open(".")
	if err != nil {
		return err
	}
	defer directory.Close()
	fd := int(directory.Fd())
	err = unix.RenameatxNp(fd, temporary, fd, name, unix.RENAME_SWAP)
	if errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.EINVAL) {
		return parent.Rename(temporary, name) // Some network and external disks.
	}
	if err != nil {
		return err
	}
	if changed := displacedIsExpected(); changed != nil {
		if err := unix.RenameatxNp(fd, temporary, fd, name, unix.RENAME_SWAP); err != nil {
			return errors.New("Another program saved this file at the same moment, and its version could not be put back. Inspect the file before continuing.")
		}
		return changed
	}
	return nil
}

// Finder tags, quarantine and similar data belong to the file, not its bytes.
func copyExtendedAttributes(source string, target *os.File) {
	size, err := unix.Llistxattr(source, nil)
	if err != nil || size <= 0 {
		return
	}
	names := make([]byte, size)
	if size, err = unix.Llistxattr(source, names); err != nil {
		return
	}
	for _, name := range bytes.Split(bytes.TrimSuffix(names[:size], []byte{0}), []byte{0}) {
		length, err := unix.Lgetxattr(source, string(name), nil)
		if err != nil || length > 1<<20 {
			continue
		}
		value := make([]byte, length)
		if length, err = unix.Lgetxattr(source, string(name), value); err == nil {
			_ = unix.Fsetxattr(int(target.Fd()), string(name), value[:length], 0)
		}
	}
}
