package gitstore

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/format/idxfile"
	"github.com/go-git/go-git/v5/plumbing/format/objfile"
	"github.com/go-git/go-git/v5/plumbing/format/packfile"
	"github.com/go-git/go-git/v5/storage/filesystem/dotgit"

	"github.com/erga-sh/erga/internal/storage"
)

// renameSizes indexes each pack at most once per diff and keeps no open files.
type renameSizes struct {
	dir   *dotgit.DotGit
	packs []renamePack
}

type renamePack struct {
	hash  plumbing.Hash
	index *idxfile.MemoryIndex
}

func (s *renameSizes) blobSize(h plumbing.Hash) (int64, error) {
	file, err := s.dir.Object(h)
	if err == nil {
		defer func() { _ = file.Close() }()
		reader, err := objfile.NewReader(file)
		if err != nil {
			return 0, err
		}
		defer func() { _ = reader.Close() }()
		kind, size, err := reader.Header()
		if err != nil {
			return 0, err
		}
		if kind != plumbing.BlobObject || size < 0 {
			return 0, fmt.Errorf("invalid blob header for %s", h)
		}
		return size, nil
	}
	if !errors.Is(err, os.ErrNotExist) && !errors.Is(err, plumbing.ErrObjectNotFound) {
		return 0, err
	}
	if s.packs == nil {
		hashes, err := s.dir.ObjectPacks()
		if err != nil {
			return 0, err
		}
		s.packs = make([]renamePack, len(hashes))
		for i, hash := range hashes {
			s.packs[i].hash = hash
		}
	}
	for i := range s.packs {
		pack := &s.packs[i]
		if pack.index == nil {
			f, err := s.dir.ObjectPackIdx(pack.hash)
			if err != nil {
				return 0, err
			}
			index := idxfile.NewMemoryIndex()
			if err := errors.Join(idxfile.NewDecoder(f).Decode(index), f.Close()); err != nil {
				return 0, err
			}
			pack.index = index
		}
		offset, err := pack.index.FindOffset(h)
		if errors.Is(err, plumbing.ErrObjectNotFound) {
			continue
		}
		if err != nil {
			return 0, err
		}
		f, err := s.dir.ObjectPack(pack.hash)
		if err != nil {
			return 0, err
		}
		defer func() { _ = f.Close() }()
		return packedBlobSize(f, offset)
	}
	return 0, fmt.Errorf("%w: blob %s", storage.ErrNotFound, h)
}

func packedBlobSize(file io.ReadSeeker, offset int64) (int64, error) {
	scanner := packfile.NewScanner(file)
	header, err := scanner.SeekObjectHeader(offset)
	if err != nil {
		return 0, err
	}
	if header.Length < 0 {
		return 0, fmt.Errorf("invalid packed object length at %d", offset)
	}
	switch header.Type {
	case plumbing.BlobObject:
		return header.Length, nil
	case plumbing.OFSDeltaObject, plumbing.REFDeltaObject:
		// The pack header gives the instruction length. The result size is
		// the second varint in the compressed delta prefix.
		payload, err := scanner.ReadObject()
		if err != nil {
			return 0, err
		}
		defer func() { _ = payload.Close() }()
		reader := bufio.NewReaderSize(payload, 20)
		if _, err := binary.ReadUvarint(reader); err != nil {
			return 0, err
		}
		size, err := binary.ReadUvarint(reader)
		if err != nil {
			return 0, err
		}
		if int64(size) < 0 {
			return 0, fmt.Errorf("invalid packed delta result size at %d", offset)
		}
		return int64(size), nil
	default:
		return 0, fmt.Errorf("expected a packed blob at %d, got %s", offset, header.Type)
	}
}
