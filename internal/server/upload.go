package server

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/bulgadev/crossaver/internal/blobstore"
	"github.com/bulgadev/crossaver/internal/manifest"
	"github.com/bulgadev/crossaver/internal/store"
	"github.com/bulgadev/crossaver/internal/transfer"
)

// Limits for a save uploaded in the panel. Saves are rarely more than a
// few megabytes; these only stop an upload from filling the disk.
const (
	maxUpload      = 2 << 30 // the whole request, or everything in a zip once unpacked
	maxUploadFiles = manifest.MaxEntries
)

func (p *panel) uploadForm(w http.ResponseWriter, r *http.Request, a store.Account) {
	l, err := p.uploadLine(r, a)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	p.render(w, r, uploadPage(l, ""))
}

// upload makes the save in the request the game's current save. The
// request is a multipart form: either one zip, or the files of a folder,
// each named by its path inside the folder.
func (p *panel) upload(w http.ResponseWriter, r *http.Request, a store.Account) {
	l, err := p.uploadLine(r, a)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	var current manifest.Manifest
	if l.Head != nil {
		if head, err := p.Store.Snapshot(r.Context(), a.ID, l.Head.ID); err == nil {
			current = head.Manifest
		}
	}

	err = storageFull(r.Context(), p.Store, a.ID, p.AccountQuota)
	var files []transfer.File
	if err == nil {
		files, err = p.receive(w, r, l.GameID)
	}
	var res transfer.Result
	if err == nil {
		res, err = transfer.Detect(l.GameID, current, files)
	}
	if err == nil {
		err = p.Store.ClaimBlobs(r.Context(), a.ID, p.AccountQuota, res.Manifest.Entries()...)
	}
	if err != nil {
		status := http.StatusUnprocessableEntity
		var problem transfer.Problem
		var other transfer.OtherGame
		switch {
		case errors.As(err, &other):
			err = transfer.Problem(p.otherGame(r, a, other))
		case errors.Is(err, store.ErrQuotaExceeded):
			status, err = http.StatusRequestEntityTooLarge, transfer.Problem("Your account's storage is full.")
		case !errors.As(err, &problem):
			p.fail(w, r, err)
			return
		}
		w.WriteHeader(status)
		p.render(w, r, uploadPage(l, err.Error()))
		return
	}
	snap, changed, err := p.Store.Upload(r.Context(), a.ID, l.ID, res.Manifest, store.OriginUpload, nil)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	q := url.Values{"did": {"same"}}
	if changed {
		q = url.Values{"did": {"uploaded"}, "from": {res.Kind}}
		if snap.ParentID != nil {
			q.Set("undo", strconv.FormatInt(*snap.ParentID, 10))
		}
	}
	http.Redirect(w, r, fmt.Sprintf("/games/%d?%s", l.ID, q.Encode()), http.StatusSeeOther)
}

// otherGame says which game an upload meant for another game is for, by
// its name if the account has it.
func (p *panel) otherGame(r *http.Request, a store.Account, other transfer.OtherGame) string {
	lines, err := p.Store.Lines(r.Context(), a.ID)
	if err == nil {
		for _, l := range lines {
			if other.Matches(l.GameID) {
				return "That's the save of " + l.DisplayTitle() + "."
			}
		}
	}
	return string(transfer.ErrOtherGame)
}

func (p *panel) uploadLine(r *http.Request, a store.Account) (store.Line, error) {
	id, err := pathID(r)
	if err != nil {
		return store.Line{}, err
	}
	return p.Store.LineByID(r.Context(), a.ID, id)
}

// receive stores every file in the request as a blob and returns them with
// the paths they had. A lone .zip is unpacked first.
func (p *panel) receive(w http.ResponseWriter, r *http.Request, game string) ([]transfer.File, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUpload)
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, transfer.Problem("Choose a zip or a folder to upload.")
	}
	var files []transfer.File
	var zipFile *os.File
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return nil, transfer.Problem("That upload is too big.")
		}
		if err != nil {
			return nil, err
		}
		name := partPath(part.Header.Get("Content-Disposition"))
		if part.FormName() != "files" || name == "" {
			part.Close()
			continue
		}
		if len(files) >= maxUploadFiles {
			return nil, transfer.Problem("That upload has too many files.")
		}
		if strings.HasSuffix(strings.ToLower(name), ".zip") && zipFile == nil && len(files) == 0 {
			if err := transfer.CheckName(name, game); err != nil {
				return nil, err
			}
			// Keep it aside: it's unpacked if it turns out to be the only file.
			zipFile, err = p.Blobs.TempFile()
			if err != nil {
				return nil, err
			}
			defer os.Remove(zipFile.Name())
			defer zipFile.Close()
			if _, err := io.Copy(zipFile, part); err != nil {
				if errors.As(err, &tooBig) {
					return nil, transfer.Problem("That upload is too big.")
				}
				return nil, err
			}
			files = append(files, transfer.File{Path: name})
			continue
		}
		if zipFile != nil && len(files) == 1 && files[0].SHA256 == "" {
			// The zip was one file among several: store it as a file.
			f, err := addFile(p.Blobs, zipFile, files[0].Path)
			if err != nil {
				return nil, err
			}
			files[0] = f
		}
		f, err := addFile(p.Blobs, part, name)
		if err != nil {
			if errors.As(err, &tooBig) {
				return nil, transfer.Problem("That upload is too big.")
			}
			return nil, err
		}
		files = append(files, f)
	}
	if zipFile != nil && len(files) == 1 {
		return unzip(p.Blobs, zipFile)
	}
	return files, nil
}

// receiveZip stores the files of a zip sent as the whole request body,
// as the public API takes it.
func receiveZip(w http.ResponseWriter, r *http.Request, blobs *blobstore.Store) ([]transfer.File, error) {
	body := http.MaxBytesReader(w, r.Body, maxUpload)
	f, err := blobs.TempFile()
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err := io.Copy(f, body); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return nil, transfer.Problem("That upload is too big.")
		}
		return nil, err
	}
	return unzip(blobs, f)
}

func addFile(blobs *blobstore.Store, r io.Reader, name string) (transfer.File, error) {
	if f, ok := r.(*os.File); ok {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return transfer.File{}, err
		}
	}
	hash, size, err := blobs.Add(r, manifest.MaxFileSize)
	if errors.Is(err, blobstore.ErrTooLarge) {
		return transfer.File{}, transfer.Problem(name + " is too big.")
	}
	return transfer.File{Path: name, Size: size, SHA256: hash}, err
}

func unzip(blobs *blobstore.Store, f *os.File) ([]transfer.File, error) {
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	// Names that climb out of the zip are fine here: they're only ever
	// cleaned up into save-relative paths, never written to disk.
	zr, err := zip.NewReader(f, info.Size())
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		return nil, transfer.Problem("That zip can't be opened.")
	}
	if len(zr.File) > maxUploadFiles {
		return nil, transfer.Problem("That zip has too many files.")
	}
	var files []transfer.File
	var total int64
	for _, zf := range zr.File {
		if zf.FileInfo().IsDir() {
			continue
		}
		rc, err := zf.Open()
		if err != nil {
			return nil, transfer.Problem("That zip can't be opened.")
		}
		// The sizes in a zip's header can lie; the limits below are
		// enforced on the bytes actually read.
		left := int64(maxUpload) - total
		hash, size, err := blobs.Add(rc, min(manifest.MaxFileSize, left))
		rc.Close()
		if errors.Is(err, blobstore.ErrTooLarge) {
			return nil, transfer.Problem("That zip is too big once unpacked.")
		}
		if err != nil {
			return nil, transfer.Problem("That zip can't be opened.")
		}
		total += size
		files = append(files, transfer.File{Path: zf.Name, Size: size, SHA256: hash})
	}
	return files, nil
}

// partPath is a file's path in a multipart upload. Browsers send a
// folder's files with their path inside it as the filename, which
// mime/multipart's FileName would cut down to the last element.
func partPath(disposition string) string {
	_, params, err := mime.ParseMediaType(disposition)
	if err != nil {
		return ""
	}
	return params["filename"]
}
