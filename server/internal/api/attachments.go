package api

import (
	"archive/zip"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"os"
	"path/filepath"
	"time"

	"smgo/internal/imapx"
)

// DoAttachmentsActions implements Actions\Attachments::DoAttachmentsActions:
// zips several message parts (or uploaded temp files) and returns a rawKey
// (encodeRawKey({fileName, mimeType, fileHash})) the frontend passes straight
// to ?/Raw/.../Download.
func (s *Server) DoAttachmentsActions(c *Ctx) (any, error) {
	acc, err := c.requireAccount()
	if err != nil {
		return nil, err
	}
	target, _ := c.P["target"].(string)
	if target == "" || !s.Cfg.AttachmentsActions {
		return false, nil
	}
	folderParam, _ := c.P["folder"].(string)
	fileNameParam := sanitizeFileName(paramStr(c.P, "filename"))
	rawHashes, _ := c.P["hashes"].([]any)
	if len(rawHashes) == 0 {
		return false, nil
	}

	type zipItem struct {
		uid      uint32
		fileName string
		data     []byte
	}
	items := make([]zipItem, 0, len(rawHashes))

	var cl *imapx.Client
	defer func() { if cl != nil { cl.Close() } }()

	for _, rh := range rawHashes {
		h, _ := rh.(string)
		vals := decodeRawKey(h)
		if vals == nil {
			return false, nil
		}
		fileName, _ := vals["fileName"].(string)
		if fileName == "" {
			fileName = "file.dat"
		}
		// data branch (urlsafe base64 payload, e.g. from compose)
		if dataStr, ok := vals["data"].(string); ok && dataStr != "" {
			b, err := base64.URLEncoding.DecodeString(dataStr)
			if err != nil {
				b, err = base64.RawURLEncoding.DecodeString(dataStr)
				if err != nil {
					return false, nil
				}
			}
			uid := rawKeyUID(vals["uid"])
			items = append(items, zipItem{uid: uid, fileName: fileName, data: b})
			continue
		}
		folder, _ := vals["folder"].(string)
		uid := rawKeyUID(vals["uid"])
		if folder == "" || uid == 0 {
			return false, nil
		}
		mimeIndex, _ := vals["mimeIndex"].(string)
		if cl == nil {
			d, _, derr := s.dialAccount(acc)
			if derr != nil {
				return false, nil
			}
			cl = d
		}
		data, _, partName, ferr := s.fetchPart(cl, folder, uid, mimeIndex)
		if ferr != nil {
			return false, nil
		}
		if fn, _ := vals["fileName"].(string); fn == "" && partName != "" {
			fileName = partName
		}
		items = append(items, zipItem{uid: uid, fileName: sanitizeFileName(fileName), data: data})
	}
	if len(items) == 0 {
		return false, nil
	}

	// PHP: prefix "<uid>/" when more than one distinct uid is involved,
	// "<uid>-" when a folder param was given, no prefix otherwise.
	uidCount := map[uint32]bool{}
	for _, it := range items {
		uidCount[it.uid] = true
	}
	multiUID := len(uidCount) > 1

	zipHash := randHex40()
	zipPath := filepath.Join(s.uploadsDir(acc), zipHash)
	if err := os.MkdirAll(s.uploadsDir(acc), 0o700); err != nil {
		return false, nil
	}
	f, err := os.Create(zipPath)
	if err != nil {
		return false, nil
	}
	zw := zip.NewWriter(f)
	_ = zw.SetComment("SnappyMail/" + s.Assets.Version)
	for _, it := range items {
		name := it.fileName
		if multiUID {
			name = itoa(int(it.uid)) + "/" + name
		} else if folderParam != "" {
			name = itoa(int(it.uid)) + "-" + name
		}
		w, err := zw.Create(name)
		if err != nil {
			continue
		}
		_, _ = w.Write(it.data)
	}
	if err := zw.Close(); err != nil {
		f.Close()
		return false, nil
	}
	f.Close()

	name := fileNameParam
	if name == "" {
		if folderParam != "" {
			name = "messages"
		} else {
			name = "attachments"
		}
		name += time.Now().Format("-20060102150405") + ".zip"
	}
	return map[string]any{"fileHash": encodeRawKey(map[string]any{
		"fileName":    name,
		"mimeType":    "application/zip",
		"fileHash":    zipHash,
		"accountHash": acc.Hash, // PHP encodeRawKey injects it
	})}, nil
}

func randHex40() string {
	b := make([]byte, 20)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
