package source

import (
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"strings"

	"golang.org/x/net/html/charset"
)

var badEmail = errors.New("無法讀取郵件，請匯入含有文字內容的 .eml 檔。")

func ParseEmail(raw []byte) (Item, error) {
	if len(raw) == 0 || len(raw) > maxBytes {
		return Item{}, errors.New("郵件是空的或超過大小限制。")
	}
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil || len(msg.Header) == 0 {
		return Item{}, badEmail
	}
	content, _, err := emailBody(textproto.MIMEHeader(msg.Header), msg.Body, 0)
	if err != nil || content == "" {
		return Item{}, badEmail
	}
	dec := mime.WordDecoder{CharsetReader: charset.NewReaderLabel}
	title, err := dec.DecodeHeader(msg.Header.Get("Subject"))
	if err != nil {
		return Item{}, badEmail
	}
	title = strings.TrimSpace(title)
	if title == "" {
		title = "（無主旨）"
	}
	id := strings.TrimSpace(msg.Header.Get("Message-ID"))
	if id == "" {
		id = string(raw)
	}
	item := Item{UID: fingerprint(id), Title: title, Content: content}
	if date, err := msg.Header.Date(); err == nil {
		item.Published = timestamp(date)
	}
	return item, nil
}

// Return the first plain text body, retaining HTML only as a fallback.
func emailBody(h textproto.MIMEHeader, r io.Reader, depth int) (string, bool, error) {
	if depth > 32 {
		return "", false, badEmail
	}
	disp, _, _ := mime.ParseMediaType(h.Get("Content-Disposition"))
	if disp == "attachment" {
		return "", false, nil
	}
	kind, params, err := mime.ParseMediaType(h.Get("Content-Type"))
	if h.Get("Content-Type") == "" {
		kind = "text/plain"
	} else if err != nil {
		return "", false, badEmail
	}
	if strings.HasPrefix(kind, "multipart/") {
		reader := multipart.NewReader(r, params["boundary"])
		fallback := ""
		for {
			part, err := reader.NextRawPart()
			if err == io.EOF {
				return fallback, false, nil
			}
			if err != nil {
				return "", false, badEmail
			}
			s, isPlain, err := emailBody(part.Header, part, depth+1)
			if err != nil {
				return "", false, err
			}
			if isPlain && s != "" {
				return s, true, nil
			}
			if fallback == "" {
				fallback = s
			}
		}
	}
	if kind != "text/plain" && kind != "text/html" {
		return "", false, nil
	}
	switch strings.ToLower(h.Get("Content-Transfer-Encoding")) {
	case "base64":
		r = base64.NewDecoder(base64.StdEncoding, r)
	case "quoted-printable":
		r = quotedprintable.NewReader(r)
	case "", "7bit", "8bit", "binary":
	default:
		return "", false, badEmail
	}
	if label := params["charset"]; label != "" {
		r, err = charset.NewReaderLabel(label, r)
		if err != nil {
			return "", false, badEmail
		}
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return "", false, badEmail
	}
	if kind == "text/html" {
		return plain(string(data)), false, nil
	}
	return strings.TrimSpace(string(data)), true, nil
}
