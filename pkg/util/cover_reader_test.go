package utils

import (
	"archive/zip"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func box(tag string, inside ...[]byte) []byte {
	out := make([]byte, 8)
	copy(out[4:], tag)
	for _, b := range inside {
		out = append(out, b...)
	}
	binary.BigEndian.PutUint32(out, uint32(len(out)))
	return out
}

// makeRealM4B has the atoms where real files have them, and audio that mentions a tag.
func makeRealM4B(t *testing.T, audio int64) string {
	t.Helper()
	items := box("ilst", m4bAtom("\xa9nam", "Chapter 1"), m4bAtom("\xa9alb", "Kindred"), m4bAtom("aART", "Octavia E. Butler"), m4bAtom("covr", "picture"))
	moov := box("moov", box("mvhd", make([]byte, 100)), box("udta", box("meta", make([]byte, 4), box("hdlr", make([]byte, 25)), items)))
	path := filepath.Join(t.TempDir(), "x.m4b")
	f, err := os.Create(path)
	require.NoError(t, err)
	defer f.Close()
	head := box("ftyp", []byte("M4B "))
	mdat := box("mdat", m4bAtom("\xa9nam", "wrong"))
	size := int64(len(mdat)) + audio
	binary.BigEndian.PutUint32(mdat, uint32(size))
	_, err = f.Write(append(head, mdat...))
	require.NoError(t, err)
	_, err = f.WriteAt(moov, int64(len(head))+size)
	require.NoError(t, err)
	return path
}

func TestM4B_SkipsTheAudio(t *testing.T) {
	path := makeRealM4B(t, 3<<30) // a file with a hole: 3 GB that take no space
	meta, err := ReadMetadata(path)
	require.NoError(t, err)
	assert.Equal(t, "Chapter 1", meta.Title)
	assert.Equal(t, "Kindred", meta.Album)
	assert.Equal(t, "Octavia E. Butler", meta.Author)
	cover, err := ReadCover(path)
	require.NoError(t, err)
	assert.Equal(t, "picture", string(cover))
}

func TestMP3_AlbumCoverAndDamagedSize(t *testing.T) {
	frames := id3Frame("TIT2", "Track 1")
	frames = append(frames, id3Frame("TALB", "Kindred")...)
	for _, apic := range []string{"image/png\x00\x04back\x00BACK", "image/png\x00\x03\x00FRONT"} {
		frames = append(frames, id3Frame("APIC", apic)...)
	}
	header := []byte("ID3\x03\x00\x00\x7f\x7f\x7f\x7f") // claims 256 MB
	path := filepath.Join(t.TempDir(), "x.mp3")
	require.NoError(t, os.WriteFile(path, append(header, frames...), 0o644))

	meta, err := ReadMetadata(path)
	require.NoError(t, err)
	assert.Equal(t, "Kindred", meta.Album)
	cover, err := ReadCover(path)
	require.NoError(t, err)
	assert.Equal(t, "FRONT", string(cover))
}

func TestEPUB_Cover(t *testing.T) {
	for name, opf := range map[string]string{
		"epub 3": `<package><metadata/><manifest><item id="a" href="b.jpg" media-type="image/jpeg"/><item id="b" href="img/c%201.jpg" media-type="image/jpeg" properties="cover-image"/></manifest></package>`,
		"epub 2": `<package><metadata><meta name="cover" content="b"/></metadata><manifest><item id="cover-page" href="cover.png" media-type="image/png"/><item id="b" href="img/c%201.jpg" media-type="image/jpeg"/></manifest></package>`,
		"none":   `<package><metadata/><manifest><item id="a" href="b.jpg" media-type="image/jpeg"/></manifest></package>`,
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "x.epub")
			f, err := os.Create(path)
			require.NoError(t, err)
			w := zip.NewWriter(f)
			for n, body := range map[string]string{
				"META-INF/container.xml": `<container><rootfiles><rootfile full-path="OPS/x.opf"/></rootfiles></container>`,
				"OPS/x.opf":              opf, "OPS/img/c 1.jpg": "right", "OPS/b.jpg": "wrong", "OPS/cover.png": "wrong",
			} {
				e, err := w.Create(n)
				require.NoError(t, err)
				_, _ = e.Write([]byte(body))
			}
			require.NoError(t, w.Close())
			require.NoError(t, f.Close())
			cover, err := ReadCover(path)
			require.NoError(t, err)
			if name == "none" {
				assert.Nil(t, cover)
			} else {
				assert.Equal(t, "right", string(cover))
			}
		})
	}
}

func TestCBZ_FirstPage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.cbz")
	f, err := os.Create(path)
	require.NoError(t, err)
	w := zip.NewWriter(f)
	for _, n := range []string{"info.xml", "v1/002.jpg", "v1/001.JPG", "__MACOSX/000.jpg"} {
		e, err := w.Create(n)
		require.NoError(t, err)
		_, _ = e.Write([]byte(n))
	}
	require.NoError(t, w.Close())
	require.NoError(t, f.Close())
	cover, err := ReadCover(path)
	require.NoError(t, err)
	assert.Equal(t, "v1/001.JPG", string(cover))
}

func TestReadOPF(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.opf")
	require.NoError(t, os.WriteFile(path, []byte(`<package xmlns="http://www.idpf.org/2007/opf"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>Wintersteel</dc:title><dc:creator>Will Wight</dc:creator><dc:date>2020-10-06</dc:date></metadata></package>`), 0o644))
	meta, err := ReadOPF(path)
	require.NoError(t, err)
	assert.Equal(t, "Wintersteel", meta.Title)
	assert.Equal(t, "Will Wight", meta.Author)
	assert.Equal(t, "2020", meta.Year)
}
