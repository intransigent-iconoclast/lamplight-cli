package utils

import (
	"archive/zip"
	"encoding/binary"
	"encoding/xml"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// BookMetadata holds whatever we could pull out of a file.
// Empty string means we didn't find it.
type BookMetadata struct {
	Title     string
	Author    string
	Year      string
	Publisher string
	ISBN      string
	Album     string // the whole audiobook, where Title is often one chapter
	Format    string // epub, pdf, mobi, mp3, m4b, azw3, cbz, cbr …
}

// The most that is read of one part of a file.
const (
	maxText  = 64 << 10
	maxOPF   = 8 << 20
	maxCover = 20 << 20
)

// ReadMetadata reads metadata from a book file.
// Falls back to filename parsing if deep reading isn't supported or fails.
func ReadMetadata(path string) (*BookMetadata, error) {
	ext := strings.ToLower(filepath.Ext(path))
	meta := &BookMetadata{Format: FormatFromExt(ext)}

	var err error
	switch meta.Format {
	case "epub":
		err = readEPUB(path, meta)
	case "mp3":
		err = readID3v2(path, meta)
	case "m4b":
		err = readM4B(path, meta)
	}

	// if deep reading failed or left fields empty, try the filename
	if meta.Title == "" || meta.Author == "" {
		parseFilename(filepath.Base(path), meta)
	}

	return meta, err
}

// FormatFromExt maps a file extension to a human-readable format label.
func FormatFromExt(ext string) string {
	switch strings.ToLower(strings.TrimPrefix(ext, ".")) {
	case "epub":
		return "epub"
	case "pdf":
		return "pdf"
	case "mobi", "azw", "azw3":
		return "mobi"
	case "mp3":
		return "mp3"
	case "m4b", "m4a":
		return "m4b"
	case "cbz":
		return "cbz"
	case "cbr":
		return "cbr"
	default:
		return strings.ToLower(strings.TrimPrefix(ext, "."))
	}
}

// --- EPUB ---

// epub/META-INF/container.xml
type epubContainer struct {
	Rootfiles []struct {
		FullPath string `xml:"full-path,attr"`
	} `xml:"rootfiles>rootfile"`
}

// OPF package metadata (Dublin Core subset we care about)
type opfMetadata struct {
	Titles      []string `xml:"metadata>title"`
	Creators    []string `xml:"metadata>creator"`
	Dates       []string `xml:"metadata>date"`
	Publishers  []string `xml:"metadata>publisher"`
	Identifiers []struct {
		Scheme string `xml:"scheme,attr"`
		Value  string `xml:",chardata"`
	} `xml:"metadata>identifier"`
}

func readEPUB(path string, meta *BookMetadata) error {
	r, err := zip.OpenReader(path)
	if err != nil {
		return err
	}
	defer r.Close()

	// find the OPF path from container.xml
	opfPath, err := epubOPFPath(r)
	if err != nil {
		return err
	}

	opfFile := zipFind(r, opfPath)
	if opfFile == nil {
		return nil
	}
	rc, err := opfFile.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	return readOPF(rc, meta)
}

// ReadOPF reads the details from an .opf file, as Calibre and others keep beside a book.
func ReadOPF(path string) (*BookMetadata, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	meta := &BookMetadata{}
	return meta, readOPF(f, meta)
}

func readOPF(r io.Reader, meta *BookMetadata) error {
	data, err := io.ReadAll(io.LimitReader(r, maxOPF))
	if err != nil {
		return err
	}
	var pkg opfMetadata
	if err := xml.Unmarshal(data, &pkg); err != nil {
		return err
	}

	if len(pkg.Titles) > 0 {
		meta.Title = strings.TrimSpace(pkg.Titles[0])
	}
	if len(pkg.Creators) > 0 {
		meta.Author = strings.TrimSpace(pkg.Creators[0])
	}
	if len(pkg.Dates) > 0 {
		meta.Year = extractYear(pkg.Dates[0])
	}
	if len(pkg.Publishers) > 0 {
		meta.Publisher = strings.TrimSpace(pkg.Publishers[0])
	}
	for _, id := range pkg.Identifiers {
		if strings.EqualFold(id.Scheme, "isbn") || strings.HasPrefix(id.Value, "978") || strings.HasPrefix(id.Value, "979") {
			meta.ISBN = strings.TrimSpace(id.Value)
			break
		}
	}

	return nil
}

func epubOPFPath(r *zip.ReadCloser) (string, error) {
	f := zipFind(r, "META-INF/container.xml")
	if f == nil {
		return "", nil
	}
	rc, err := f.Open()
	if err != nil {
		return "", err
	}
	defer rc.Close()

	var c epubContainer
	if err := xml.NewDecoder(rc).Decode(&c); err != nil {
		return "", err
	}
	if len(c.Rootfiles) > 0 {
		return c.Rootfiles[0].FullPath, nil
	}
	return "", nil
}

func zipFind(r *zip.ReadCloser, name string) *zip.File {
	for _, f := range r.File {
		if f.Name == name {
			return f
		}
	}
	// some EPUBs don't normalise case
	lower := strings.ToLower(name)
	for _, f := range r.File {
		if strings.ToLower(f.Name) == lower {
			return f
		}
	}
	return nil
}

// --- ID3v2 (MP3) ---

func readID3v2(path string, meta *BookMetadata) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	return id3Frames(f, func(id string, body *io.SectionReader) error {
		switch id {
		case "TIT2", "TALB", "TPE1", "TPE2", "TYER", "TDRC", "TPUB":
		default:
			return nil
		}
		frame, err := io.ReadAll(io.LimitReader(body, maxText))
		if err != nil || len(frame) < 2 {
			return err
		}
		// text frames: first byte is encoding
		text := id3DecodeText(frame[0], frame[1:])
		switch id {
		case "TIT2":
			meta.Title = text
		case "TALB":
			meta.Album = text
		case "TPE1", "TPE2":
			if meta.Author == "" {
				meta.Author = text
			}
		case "TYER", "TDRC":
			if meta.Year == "" {
				meta.Year = extractYear(text)
			}
		case "TPUB":
			meta.Publisher = text
		}
		return nil
	})
}

// id3Frames calls each for every frame of an ID3v2.3 or 2.4 tag. Nothing is read
// beyond the frame headers, so what a damaged header claims costs no memory.
func id3Frames(f *os.File, each func(id string, body *io.SectionReader) error) error {
	header := make([]byte, 10)
	if _, err := io.ReadFull(f, header); err != nil {
		return err
	}
	if string(header[0:3]) != "ID3" {
		return nil // no ID3v2 tag
	}
	info, err := f.Stat()
	if err != nil {
		return err
	}
	// total tag size is syncsafe encoded
	end := min(10+int64(id3SyncsafeInt(header[6:10])), info.Size())

	for pos := int64(10); pos+10 < end; {
		frame := make([]byte, 10)
		if _, err := f.ReadAt(frame, pos); err != nil {
			return err
		}
		if frame[0] == 0 {
			break // padding
		}
		size := int64(binary.BigEndian.Uint32(frame[4:8]))
		if header[3] >= 4 {
			size = int64(id3SyncsafeInt(frame[4:8]))
		}
		pos += 10
		if size <= 0 || pos+size > end {
			break
		}
		if err := each(string(frame[:4]), io.NewSectionReader(f, pos, size)); err != nil {
			return err
		}
		pos += size
	}
	return nil
}

func id3SyncsafeInt(b []byte) int {
	return int(b[0])<<21 | int(b[1])<<14 | int(b[2])<<7 | int(b[3])
}

func id3DecodeText(enc byte, data []byte) string {
	switch enc {
	case 0x01: // UTF-16 with BOM
		if len(data) < 2 {
			return ""
		}
		bigEndian := false
		if data[0] == 0xFF && data[1] == 0xFE {
			data = data[2:] // LE BOM
		} else if data[0] == 0xFE && data[1] == 0xFF {
			data = data[2:] // BE BOM
			bigEndian = true
		}
		// strip UTF-16 null terminator (two zero bytes) before decoding
		for len(data) >= 2 && data[len(data)-2] == 0 && data[len(data)-1] == 0 {
			data = data[:len(data)-2]
		}
		return decodeUTF16(data, bigEndian)
	case 0x02: // UTF-16BE without BOM
		for len(data) >= 2 && data[len(data)-2] == 0 && data[len(data)-1] == 0 {
			data = data[:len(data)-2]
		}
		return decodeUTF16(data, true)
	default: // 0x00 ISO-8859-1, 0x03 UTF-8
		for len(data) > 0 && data[len(data)-1] == 0 {
			data = data[:len(data)-1]
		}
		return strings.TrimSpace(string(data))
	}
}

func decodeUTF16(data []byte, bigEndian bool) string {
	if len(data) == 0 {
		return ""
	}
	runes := make([]rune, 0, len(data)/2)
	for i := 0; i+1 < len(data); i += 2 {
		var r uint16
		if bigEndian {
			r = binary.BigEndian.Uint16(data[i : i+2])
		} else {
			r = binary.LittleEndian.Uint16(data[i : i+2])
		}
		runes = append(runes, rune(r))
	}
	return strings.TrimSpace(string(runes))
}

// --- M4B (MP4 atoms) ---
// Finds the iTunes metadata atoms (moov/udta/meta/ilst) by their sizes. The audio,
// often hundreds of megabytes, is skipped without being read.

func readM4B(path string, meta *BookMetadata) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	var albumArtist string
	fields := map[string]*string{
		"\xa9nam": &meta.Title,
		"\xa9alb": &meta.Album,
		"\xa9ART": &meta.Author,
		"aART":    &albumArtist,
		"\xa9day": &meta.Year,
	}
	err = m4bItems(f, func(tag string, value *io.SectionReader) error {
		field := fields[tag]
		if field == nil || *field != "" {
			return nil
		}
		text, err := io.ReadAll(io.LimitReader(value, maxText))
		*field = strings.TrimSpace(string(text))
		return err
	})
	if meta.Author == "" {
		meta.Author = albumArtist
	}
	if meta.Year != "" {
		meta.Year = extractYear(meta.Year)
	}
	return err
}

type atom struct {
	tag        string
	start, end int64 // of what is inside
}

// atoms lists the atoms between start and end, from their headers alone.
func atoms(f *os.File, start, end int64) ([]atom, error) {
	var out []atom
	for start+8 <= end && len(out) < 10_000 {
		header := make([]byte, 16)
		if n, err := f.ReadAt(header, start); err != nil && n < 8 {
			return out, err
		}
		size, inside := int64(binary.BigEndian.Uint32(header)), int64(8)
		switch size {
		case 0: // up to the end
			size = end - start
		case 1: // a 64-bit size follows
			size, inside = int64(binary.BigEndian.Uint64(header[8:])), 16
		}
		if size < inside || size > end-start {
			break // damaged
		}
		out = append(out, atom{string(header[4:8]), start + inside, start + size})
		start += size
	}
	return out, nil
}

// m4bItems calls each with the value of every iTunes metadata item.
func m4bItems(f *os.File, each func(tag string, value *io.SectionReader) error) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	start, end := int64(0), info.Size()
	for _, tag := range []string{"moov", "udta", "meta", "ilst"} {
		found, err := atoms(f, start, end)
		if err != nil {
			return err
		}
		for _, a := range found {
			if a.tag == tag {
				start, end = a.start, a.end
				if tag == "meta" {
					start += 4 // version and flags
				}
				break
			}
		}
	}
	items, err := atoms(f, start, end)
	if err != nil {
		return err
	}
	for _, item := range items {
		if item.tag == "mdat" || item.tag == "moov" {
			continue
		}
		parts, err := atoms(f, item.start, item.end)
		if err != nil {
			continue // not an item
		}
		for _, p := range parts {
			// a value starts with its type and locale, 4 bytes each
			if p.tag == "data" && p.end-p.start > 8 {
				if err := each(item.tag, io.NewSectionReader(f, p.start+8, p.end-p.start-8)); err != nil {
					return err
				}
				break
			}
		}
	}
	return nil
}

// --- filename fallback ---

// parseFilename tries "Author - Title" or just uses the name as the title.
func parseFilename(name string, meta *BookMetadata) {
	// strip extension
	name = strings.TrimSuffix(name, filepath.Ext(name))
	name = strings.TrimSpace(name)

	if idx := strings.Index(name, " - "); idx > 0 {
		left := strings.TrimSpace(name[:idx])
		right := strings.TrimSpace(name[idx+3:])
		if meta.Author == "" {
			meta.Author = left
		}
		if meta.Title == "" {
			meta.Title = right
		}
	} else if meta.Title == "" {
		meta.Title = name
	}
}

// extractYear pulls the first 4-digit year out of a date string.
func extractYear(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 4 && isDigits(s[:4]) {
		return s[:4]
	}
	return s
}

func isDigits(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}
