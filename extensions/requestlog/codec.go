package requestlog

// This codec traverses JSON tokens to scrub credential members without decoding
// complete documents into maps. Ordinary application JSON uses common.*.
import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/andybalholm/brotli"
	"github.com/klauspost/compress/zstd"
	"io"
	"mime"
	"mime/multipart"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/google/uuid"
)

func credentialKey(key string) bool {
	key = strings.ToLower(strings.NewReplacer("-", "", "_", "", " ", "").Replace(key))
	switch key {
	case "authorization", "proxyauthorization", "cookie", "setcookie", "apikey", "xapikey", "xgoogapikey", "accesstoken", "refreshtoken", "idtoken", "password", "clientsecret", "secret", "sessionid", "sessiontoken", "taskartifacttoken":
		return true
	}
	return strings.HasSuffix(key, "apikey") || strings.HasSuffix(key, "password")
}
func safeQuery(q url.Values) string {
	result := url.Values{}
	for key, values := range q {
		if !credentialKey(key) && !strings.EqualFold(key, "key") {
			result[key] = values
		}
	}
	return result.Encode()
}

type payloadCodec struct {
	job  *capture
	side string
}

func (c payloadCodec) json(src io.Reader, dst io.Writer) error {
	decoder := json.NewDecoder(src)
	decoder.UseNumber()
	if err := c.value(decoder, dst, "", 0); err != nil {
		return err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return fmt.Errorf("invalid trailing JSON")
	}
	return nil
}
func (c payloadCodec) value(decoder *json.Decoder, dst io.Writer, key string, depth int) error {
	if depth > 512 {
		return fmt.Errorf("JSON nesting exceeds log parser limit")
	}
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	if c.side == "response" && depth == 1 {
		if key == "error" && token != nil {
			c.job.entry.Outcome = "failed"
		}
		if kind, ok := token.(string); ok && key == "type" && (kind == "error" || kind == "response.failed" || kind == "response.incomplete") {
			c.job.entry.Outcome = "failed"
		}
	}
	if delim, ok := token.(json.Delim); ok {
		switch delim {
		case '{', '[':
			if _, err = fmt.Fprint(dst, string(delim)); err != nil {
				return err
			}
			first := true
			for decoder.More() {
				name := ""
				if delim == '{' {
					t, e := decoder.Token()
					if e != nil {
						return e
					}
					name = t.(string)
				}
				target := dst
				if delim == '{' && credentialKey(name) {
					target = io.Discard
				} else {
					if !first {
						if _, err = io.WriteString(dst, ","); err != nil {
							return err
						}
					}
					first = false
					if delim == '{' {
						encoded, e := common.Marshal(name)
						if e != nil {
							return e
						}
						if _, err = dst.Write(encoded); err != nil {
							return err
						}
						if _, err = io.WriteString(dst, ":"); err != nil {
							return err
						}
					}
				}
				if err = c.value(decoder, target, name, depth+1); err != nil {
					return err
				}
			}
			end, e := decoder.Token()
			if e != nil {
				return e
			}
			_, err = fmt.Fprint(dst, end)
			return err
		default:
			return fmt.Errorf("unexpected JSON delimiter")
		}
	}
	if value, ok := token.(string); ok && dst != io.Discard {
		// Socket payloads are nested JSON strings. Scrub their members too.
		if c.job.socket && key == "data" && strings.HasPrefix(strings.TrimSpace(value), "{") {
			var clean bytes.Buffer
			if err = c.json(strings.NewReader(value), &clean); err != nil {
				return err
			}
			token = clean.String()
		} else if c.job.cfg.SaveMedia {
			mediaType, encoded := "", ""
			if strings.HasPrefix(value, "data:") {
				header, body, found := strings.Cut(value, ",")
				if found && strings.HasSuffix(header, ";base64") {
					mediaType = strings.TrimSuffix(strings.TrimPrefix(header, "data:"), ";base64")
					encoded = body
				}
			} else if key == "b64_json" {
				mediaType = "image/png"
				encoded = value
			}
			if encoded != "" {
				if err = c.attachment("embedded", mediaType, base64.NewDecoder(base64.StdEncoding, strings.NewReader(encoded))); err != nil {
					return err
				}
			}
		}
	}
	encoded, err := common.Marshal(token)
	if err != nil {
		return err
	}
	_, err = dst.Write(encoded)
	return err
}
func (c payloadCodec) attachment(name, contentType string, src io.Reader) error {
	id := uuid.NewString()
	path := filepath.Join(c.job.dir, id)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	size, copyErr := io.Copy(&archiveWriter{file: f, job: c.job}, src)
	closeErr := f.Close()
	if copyErr != nil {
		_ = os.Remove(path)
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	c.job.meta.Files = append(c.job.meta.Files, File{ID: id, Name: filepath.Base(name), ContentType: contentType, Size: size, Side: c.side})
	return nil
}
func (c payloadCodec) multipart(src io.Reader, dst io.Writer, boundary string) error {
	reader := multipart.NewReader(src, boundary)
	fields := make(map[string][]string)
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if credentialKey(part.FormName()) {
			_, err = io.Copy(io.Discard, part)
		} else if part.FileName() != "" {
			if c.job.cfg.SaveMedia {
				err = c.attachment(part.FileName(), part.Header.Get("Content-Type"), part)
			} else {
				_, err = io.Copy(io.Discard, part)
			}
		} else {
			// Large non-file fields are archived as attachments to bound parsing memory.
			value, e := io.ReadAll(io.LimitReader(part, (1<<20)+1))
			err = e
			if len(value) > 1<<20 {
				if c.job.cfg.SaveMedia {
					err = c.attachment(part.FormName(), "text/plain", io.MultiReader(bytes.NewReader(value), part))
				} else {
					_, err = io.Copy(io.Discard, part)
				}
			} else {
				fields[part.FormName()] = append(fields[part.FormName()], string(value))
			}
		}
		_ = part.Close()
		if err != nil {
			return err
		}
	}
	data, err := common.Marshal(fields)
	if err != nil {
		return err
	}
	_, err = dst.Write(data)
	return err
}
func (c payloadCodec) events(src io.Reader, dst io.Writer) error {
	reader := bufio.NewReader(src)
	var event []string
	for {
		line, err := reader.ReadString('\n')
		if err != nil && err != io.EOF {
			return err
		}
		if line != "" {
			event = append(event, line)
		}
		if strings.TrimSpace(line) == "" || err == io.EOF {
			var data []string
			for _, part := range event {
				if value, ok := strings.CutPrefix(strings.TrimRight(part, "\r\n"), "data:"); ok {
					data = append(data, strings.TrimPrefix(value, " "))
				}
			}
			joined := strings.Join(data, "\n")
			if joined != "" && joined != "[DONE]" {
				var clean bytes.Buffer
				if e := c.json(strings.NewReader(joined), &clean); e != nil {
					trimmed := strings.TrimSpace(joined)
					if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
						return e
					}
					for _, part := range event {
						if _, err := io.WriteString(dst, part); err != nil {
							return err
						}
					}
					event = nil
					if err == io.EOF {
						return nil
					}
					continue
				}
				wrote := false
				for _, part := range event {
					if strings.HasPrefix(part, "data:") {
						if !wrote {
							if _, e := fmt.Fprintf(dst, "data: %s\n", clean.Bytes()); e != nil {
								return e
							}
							wrote = true
						}
					} else {
						if _, e := io.WriteString(dst, part); e != nil {
							return e
						}
					}
				}
			} else {
				for _, part := range event {
					if _, e := io.WriteString(dst, part); e != nil {
						return e
					}
				}
			}
			event = nil
		}
		if err == io.EOF {
			return nil
		}
	}
}
func (c payloadCodec) archive(contentType string) error {
	pending := filepath.Join(c.job.dir, c.side+".pending")
	src, err := os.Open(pending)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer src.Close()
	defer os.Remove(pending)
	info, err := src.Stat()
	if err != nil {
		return err
	}
	target := filepath.Join(c.job.dir, c.side+".body")
	dst, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer dst.Close()
	output := &archiveWriter{file: dst, job: c.job}
	var input io.Reader = src
	headers := c.job.meta.RequestHeaders
	if c.side == "response" {
		headers = c.job.meta.ResponseHeaders
	}
	encoding := strings.Join(headers["Content-Encoding"], "")
	switch encoding {
	case "gzip":
		reader, e := gzip.NewReader(src)
		if e != nil {
			return e
		}
		defer reader.Close()
		input = reader
	case "br":
		input = brotli.NewReader(src)
	case "zstd":
		reader, e := zstd.NewReader(src, zstd.WithDecoderMaxMemory(8<<20), zstd.WithDecoderConcurrency(1))
		if e != nil {
			return e
		}
		defer reader.Close()
		input = reader
	}
	mediaType, params, _ := mime.ParseMediaType(contentType)
	if mediaType == "" || mediaType == "application/octet-stream" || mediaType == "text/plain" {
		reader := bufio.NewReader(input)
		prefix, _ := reader.Peek(512)
		prefix = bytes.TrimSpace(prefix)
		if len(prefix) > 0 && (prefix[0] == '{' || prefix[0] == '[') {
			mediaType = "application/json"
		}
		input = reader
	}
	switch {
	case info.Size() == 0:
	case strings.Contains(mediaType, "json") && mediaType != "application/x-ndjson":
		err = c.json(input, output)
	case mediaType == "application/x-ndjson":
		reader := bufio.NewReader(input)
		for {
			line, e := reader.ReadBytes('\n')
			if e != nil && e != io.EOF {
				err = e
				break
			}
			if len(bytes.TrimSpace(line)) > 0 {
				if err = c.json(bytes.NewReader(line), output); err != nil {
					break
				}
				if _, err = io.WriteString(output, "\n"); err != nil {
					break
				}
			}
			if e == io.EOF {
				break
			}
		}
	case mediaType == "text/event-stream":
		err = c.events(input, output)
	case mediaType == "multipart/form-data":
		err = c.multipart(input, output, params["boundary"])
	case mediaType == "application/x-www-form-urlencoded":
		var data []byte
		data, err = io.ReadAll(io.LimitReader(input, 1<<20+1))
		if len(data) > 1<<20 {
			err = fmt.Errorf("form exceeds log parser limit")
		}
		if err == nil {
			var q url.Values
			q, err = url.ParseQuery(string(data))
			if err == nil {
				_, err = io.WriteString(output, safeQuery(q))
			}
		}
	case strings.HasPrefix(mediaType, "text/"):
		_, err = io.Copy(output, input)
	default:
		if c.job.cfg.SaveMedia {
			err = c.attachment(c.side, mediaType, input)
		}
	}
	if err != nil {
		_ = dst.Close()
		_ = os.Remove(target)
		return err
	}
	return dst.Close()
}
