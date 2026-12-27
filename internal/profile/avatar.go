package profile

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"path/filepath"
	"time"

	bz "github.com/StarRainer/botzone-cli/internal/botzone"
	"github.com/StarRainer/botzone-cli/internal/fileio"
)

// imageSize checks the image container and reads dimensions without decoding
// pixels. Both local uploads and remote verification need a complete file.
func imageSize(data []byte) (string, int, int, error) {
	if bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")) {
		if width, height, ok := pngSize(data); ok {
			return "png", width, height, nil
		}
	}
	if bytes.HasPrefix(data, []byte{0xff, 0xd8}) && bytes.HasSuffix(data, []byte{0xff, 0xd9}) {
		if width, height, ok := jpegSize(data); ok {
			return "jpg", width, height, nil
		}
	}
	return "", 0, 0, bz.Invalid("Provide a square PNG or JPEG image.")
}

// pngSize checks chunk lengths and CRCs and requires image data before the end chunk.
func pngSize(data []byte) (int, int, bool) {
	// Each chunk after the signature has a length, type, payload and CRC.
	// The checksum covers the type and payload only.
	hasPixels := false
	for pos := 8; pos+12 <= len(data); {
		length := int(binary.BigEndian.Uint32(data[pos:]))
		end := pos + 8 + length
		if length < 0 || end < pos+8 || end+4 > len(data) {
			break
		}
		if crc32.ChecksumIEEE(data[pos+4:end]) != binary.BigEndian.Uint32(data[end:]) {
			break
		}
		kind := string(data[pos+4 : pos+8])
		if kind == "IEND" {
			if length == 0 && end+4 == len(data) && hasPixels {
				width := int(binary.BigEndian.Uint32(data[16:]))
				height := int(binary.BigEndian.Uint32(data[20:]))
				return width, height, true
			}
			break
		}
		if kind == "IDAT" && length > 0 {
			hasPixels = true
		}
		pos = end + 4
	}
	return 0, 0, false
}

// jpegSize reads frame dimensions and requires data after the scan header.
func jpegSize(data []byte) (int, int, bool) {
	width, height := -1, -1
	for pos := 2; pos+4 <= len(data) && data[pos] == 0xff; {
		marker := data[pos+1]
		if marker == 0xff {
			pos++
			continue
		}
		size := int(binary.BigEndian.Uint16(data[pos+2:]))
		next := pos + 2 + size
		if size < 2 || next > len(data) {
			break
		}
		// Start-of-frame markers SOF0 through SOF2 carry the dimensions.
		if marker >= 0xc0 && marker <= 0xc2 && size >= 11 {
			width = int(binary.BigEndian.Uint16(data[pos+7:]))
			height = int(binary.BigEndian.Uint16(data[pos+5:]))
		}
		if marker == 0xda {
			// Require scan data between the SOS header and the final EOI marker.
			if width >= 0 && size >= 8 && next < len(data)-2 {
				return width, height, true
			}
			break
		}
		pos = next
	}
	return 0, 0, false
}

// picture validates a square avatar and returns its metadata and upload bytes.
func picture(path string) (bz.Object, []byte, error) {
	data, err := fileio.ReadLocal(path, bz.PageLimit)
	if err != nil {
		return nil, nil, err
	}
	format, width, height, err := imageSize(data)
	if err != nil {
		return nil, nil, err
	}
	if width <= 0 || width != height {
		return nil, nil, bz.Invalid("Use a square avatar.")
	}
	metadata := fileio.Metadata(data).With(bz.Object{
		"file":   filepath.Base(path),
		"format": format,
		"width":  width,
		"height": height,
	})
	return metadata, data, nil
}

// avatarHash fetches a fresh public avatar and hashes its validated image bytes.
func avatarHash(client *bz.Client, accountID string) (string, error) {
	// Ask for a fresh copy so a cached avatar cannot confirm a change.
	path := fmt.Sprintf("/avatar/%s.png?large=true&v=%d", accountID, time.Now().UnixNano())
	data, err := client.Get(path, false)
	if err != nil {
		return "", err
	}
	if _, _, _, err := imageSize(data); err != nil {
		return "", bz.Invalid("Could not verify the remote avatar. Check it manually.")
	}
	return fileio.Digest(data), nil
}
