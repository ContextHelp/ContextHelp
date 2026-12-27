package providers

import (
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"slices"
)

// ffmpeg and the speech tools decide what a file is from its bytes, and
// several formats they know (playlists, manifests, scripts) name other
// files and URLs to read. So media is recognised here, by its container,
// and ffmpeg is told which demuxer to use instead of choosing.

// MediaContainer is an audio or video container SniffMedia recognises.
type MediaContainer struct {
	// Ext is the file extension of the container.
	Ext string
	// Demuxer is ffmpeg's name for its demuxer.
	Demuxer string
}

var (
	containerWAV  = MediaContainer{".wav", "wav"}
	containerAVI  = MediaContainer{".avi", "avi"}
	containerOgg  = MediaContainer{".ogg", "ogg"}
	containerFLAC = MediaContainer{".flac", "flac"}
	containerMKV  = MediaContainer{".mkv", "matroska"} // Matroska and WebM
	containerMP4  = MediaContainer{".mp4", demuxerMOV} // MP4, M4A, QuickTime
	containerMP3  = MediaContainer{".mp3", "mp3"}
	containerAAC  = MediaContainer{".aac", "aac"}
)

const demuxerMOV = "mov"

// sniffLen is how many leading bytes tell a container by its magic.
const sniffLen = 16

// SniffMedia reports which container the size bytes of r start as. Anything
// it does not recognise is no media.
func SniffMedia(r io.ReaderAt, size int64) (MediaContainer, bool) {
	head := readAt(r, 0, sniffLen)
	at := func(off int, magic string) bool {
		return len(head) >= off+len(magic) && head[off:off+len(magic)] == magic
	}
	switch {
	case at(0, "RIFF") && at(8, "WAVE"),
		// RF64 and BW64 are WAV past 4 GiB: their ds64 chunk is first.
		(at(0, "RF64") || at(0, "BW64")) && at(8, "WAVEds64"):
		return containerWAV, true
	case at(0, "RIFF") && at(8, "AVI "):
		return containerAVI, true
	case at(0, "OggS"):
		return containerOgg, true
	case at(0, "fLaC"):
		return containerFLAC, true
	case at(0, "\x1a\x45\xdf\xa3"):
		return containerMKV, true
	case at(0, "ID3"):
		return sniffAfterID3(r, size)
	case isISOMedia(r, size):
		return containerMP4, true
	}
	return sniffPadded(r, size, 0)
}

// sniffPadded recognises FLAC or an audio frame at off, or past the zero
// padding there. Zeros are the only prefix skipped: they also stop the
// tools that search text for a playlist or script, which other junk would
// not.
func sniffPadded(r io.ReaderAt, size, off int64) (MediaContainer, bool) {
	const maxPadding = 64 << 10
	pad := readAt(r, off, int(min(maxPadding, size-off)))
	for i := range len(pad) {
		if pad[i] != 0 {
			break
		}
		off++
	}
	head := readAt(r, off, sniffLen)
	if len(head) >= 4 && head[:4] == "fLaC" {
		return containerFLAC, true
	}
	return sniffAudioFrame(head)
}

// readAt is up to n bytes of r from off.
func readAt(r io.ReaderAt, off int64, n int) string {
	b := make([]byte, n)
	got, _ := r.ReadAt(b, off)
	return string(b[:got])
}

// maxLeadingBoxes bounds the boxes walked before the one that tells an ISO
// base media file.
const maxLeadingBoxes = 16

// isISOMedia walks the top-level boxes of an MP4 or QuickTime file: past
// filler to a file type, movie or media data box. Every size must fit the
// file, so text does not pass for a box.
func isISOMedia(r io.ReaderAt, size int64) bool {
	off := int64(0)
	for range maxLeadingBoxes {
		const header, longHeader = 8, 16
		h := readAt(r, off, longHeader)
		if len(h) < header {
			return false
		}
		length, minLength := int64(binary.BigEndian.Uint32([]byte(h[:4]))), int64(header)
		switch length {
		case 0: // to the end of the file
			length = size - off
		case 1: // a 64-bit size follows
			if len(h) < longHeader {
				return false
			}
			length, minLength = int64(binary.BigEndian.Uint64([]byte(h[header:]))), longHeader // #nosec G115 -- a negative result is refused below
		}
		if length < minLength || length > size-off {
			return false
		}
		switch h[4:header] {
		case "ftyp", "moov", "mdat":
			return true
		case "free", "skip", "wide":
			off += length
		default:
			return false
		}
	}
	return false
}

// maxID3Tags bounds the tags stacked before the audio.
const maxID3Tags = 8

// sniffAfterID3 skips ID3v2 tags, measured as ffmpeg measures them, and
// any zero padding: what follows must be FLAC or MPEG audio.
func sniffAfterID3(r io.ReaderAt, size int64) (MediaContainer, bool) {
	const header, footerFlag = 10, 0x10
	off := int64(0)
	for range maxID3Tags {
		h := readAt(r, off, header)
		if len(h) < header || h[:3] != "ID3" {
			break
		}
		// A tag ffmpeg does not take for one hides nothing from it.
		if h[3] == 0xff || h[4] == 0xff || slices.ContainsFunc([]byte(h[6:]), func(b byte) bool { return b&0x80 != 0 }) {
			return MediaContainer{}, false
		}
		length := int64(h[6])<<21 | int64(h[7])<<14 | int64(h[8])<<7 | int64(h[9])
		length += header
		if h[5]&footerFlag != 0 {
			length += header
		}
		if length > size-off {
			return MediaContainer{}, false
		}
		off += length
	}
	return sniffPadded(r, size, off)
}

// sniffAudioFrame recognises a bare MPEG audio or ADTS frame header.
func sniffAudioFrame(head string) (MediaContainer, bool) {
	if len(head) < 4 || head[0] != 0xff {
		return MediaContainer{}, false
	}
	if head[1]&0xf6 == 0xf0 {
		return containerAAC, true
	}
	version, layer := head[1]>>3&3, head[1]>>1&3
	bitrate, rate := head[2]>>4, head[2]>>2&3
	if head[1]&0xe0 != 0xe0 || version == 1 || layer == 0 || bitrate == 0xf || rate == 3 {
		return MediaContainer{}, false
	}
	return containerMP3, true
}

// ffmpegInputArgs are the arguments that give ffmpeg or ffprobe the local
// media file at path as input. They name the demuxer of the container the
// file starts as, allow no other, and allow only file access, so no input
// is read as a playlist, manifest or script. A file that is no media
// container is ErrUnusableMedia.
func ffmpegInputArgs(path string) ([]string, error) {
	f, err := os.Open(path) // #nosec G304 -- the media file the caller spooled or names
	if err != nil {
		return nil, fmt.Errorf("open media: %w", err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("open media: %w", err)
	}
	c, ok := SniffMedia(f, info.Size())
	if !ok {
		return nil, fmt.Errorf("%w: not a supported audio or video container", ErrUnusableMedia)
	}
	args := []string{"-protocol_whitelist", "file", "-format_whitelist", c.Demuxer, "-f", c.Demuxer}
	if c.Demuxer == demuxerMOV {
		// A QuickTime file may point at other files for its data.
		args = append(args, "-enable_drefs", "0", "-use_absolute_path", "0")
	}
	// The file: prefix keeps a ':' in the name from reading as a protocol.
	return append(args, "-i", "file:"+path), nil
}
