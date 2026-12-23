package utils

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// ReadCover returns the cover picture inside an .epub, .m4b, .mp3 or .cbz file, as it is
// stored there, or nothing when there is none. The caller has to check what it is.
func ReadCover(file string) ([]byte, error) {
	switch FormatFromExt(filepath.Ext(file)) {
	case "epub":
		return epubCover(file)
	case "m4b":
		return m4bCover(file)
	case "mp3":
		return mp3Cover(file)
	case "cbz":
		return cbzCover(file)
	}
	return nil, nil
}

type opfManifest struct {
	Metas []struct {
		Name    string `xml:"name,attr"`
		Content string `xml:"content,attr"`
	} `xml:"metadata>meta"`
	Items []struct {
		ID         string `xml:"id,attr"`
		Href       string `xml:"href,attr"`
		Type       string `xml:"media-type,attr"`
		Properties string `xml:"properties,attr"`
	} `xml:"manifest>item"`
}

func epubCover(file string) ([]byte, error) {
	r, err := zip.OpenReader(file)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	opfPath, err := epubOPFPath(r)
	if err != nil {
		return nil, err
	}
	var pkg opfManifest
	if f := zipFind(r, opfPath); f != nil {
		data, err := readZipped(f, maxOPF)
		if err != nil {
			return nil, err
		}
		if err := xml.Unmarshal(data, &pkg); err != nil {
			return nil, err
		}
	}
	named := ""
	for _, m := range pkg.Metas {
		if m.Name == "cover" {
			named = m.Content
		}
	}
	// EPUB 3 marks the cover; EPUB 2 names it; the rest only call it that.
	best, rank := "", 0
	for _, item := range pkg.Items {
		if !strings.HasPrefix(item.Type, "image/") {
			continue
		}
		n := 0
		switch {
		case strings.Contains(" "+item.Properties+" ", " cover-image "):
			n = 3
		case named != "" && item.ID == named:
			n = 2
		case strings.Contains(strings.ToLower(item.ID+" "+path.Base(item.Href)), "cover"):
			n = 1
		}
		if n > rank {
			best, rank = item.Href, n
		}
	}
	if best == "" {
		return nil, nil
	}
	if plain, err := url.PathUnescape(best); err == nil {
		best = plain
	}
	f := zipFind(r, path.Join(path.Dir(opfPath), best))
	if f == nil {
		return nil, nil
	}
	return readZipped(f, maxCover)
}

// cbzCover is the first page of a comic.
func cbzCover(file string) ([]byte, error) {
	r, err := zip.OpenReader(file)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	var first *zip.File
	for _, f := range r.File {
		switch strings.ToLower(path.Ext(f.Name)) {
		case ".jpg", ".jpeg", ".png", ".webp", ".gif":
			if !strings.HasPrefix(f.Name, "__MACOSX") && (first == nil || f.Name < first.Name) {
				first = f
			}
		}
	}
	if first == nil {
		return nil, nil
	}
	return readZipped(first, maxCover)
}

func readZipped(f *zip.File, limit int64) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(io.LimitReader(rc, limit))
}

func m4bCover(file string) (cover []byte, err error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	err = m4bItems(f, func(tag string, value *io.SectionReader) error {
		if tag != "covr" || cover != nil {
			return nil
		}
		var err error
		cover, err = io.ReadAll(io.LimitReader(value, maxCover))
		return err
	})
	return cover, err
}

func mp3Cover(file string) (cover []byte, err error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	front := false
	err = id3Frames(f, func(id string, body *io.SectionReader) error {
		if id != "APIC" || front {
			return nil
		}
		b, err := io.ReadAll(io.LimitReader(body, maxCover))
		if err != nil || len(b) < 4 {
			return err
		}
		// encoding, media type, 0, kind of picture, description, 0, picture
		encoding := b[0]
		_, rest, ok := bytes.Cut(b[1:], []byte{0})
		if !ok || len(rest) < 2 {
			return nil
		}
		kind, rest := rest[0], rest[1:]
		if encoding == 1 || encoding == 2 { // UTF-16 ends with two zero bytes
			for ok = false; len(rest) >= 2 && !ok; rest = rest[2:] {
				ok = rest[0] == 0 && rest[1] == 0
			}
		} else {
			_, rest, ok = bytes.Cut(rest, []byte{0})
		}
		if front = kind == 3; ok && len(rest) > 0 && (front || cover == nil) {
			cover = rest
		}
		return nil
	})
	return cover, err
}
