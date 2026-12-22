package http

import (
	"fmt"
	nethttp "net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Static mirrors express.static(dir) (serve-static 2 over send 1) mounted
// at mount: GET/HEAD requests for existing files are served (Content-Type
// of mime-types 3, Cache-Control, Last-Modified, weak ETag of the stat,
// conditional and range requests), a directory without its trailing slash
// is redirected, a directory with it serves its index.html, dotfiles are
// ignored; anything else goes to the next layer (fallthrough).
func Static(mount, dir string) MiddlewareFunction {
	return func(req *MedusaRequest, res *MedusaResponse, next NextFunction) error {
		if req.Method != nethttp.MethodGet && req.Method != nethttp.MethodHead {
			next(nil)
			return nil
		}
		original := req.URL.EscapedPath()
		// the router trimmed the (case insensitive) mount path
		rel := original
		if len(rel) >= len(mount) && strings.EqualFold(rel[:len(mount)], mount) {
			rel = rel[len(mount):]
		}
		sendPath := rel
		if rel == "" {
			// path "/" of a request without trailing slash
			sendPath = ""
		}
		decoded, ok := decodeURIComponent(sendPath)
		if !ok || strings.Contains(decoded, "\x00") {
			next(nil)
			return nil
		}
		if decoded != "" {
			decoded = path.Clean("./" + decoded)
			if strings.HasSuffix(sendPath, "/") && decoded != "/" {
				decoded += "/"
			}
		}
		if upPathRe.MatchString(decoded) {
			next(nil)
			return nil
		}
		for _, part := range strings.Split(decoded, "/") {
			if len(part) > 1 && part[0] == '.' {
				// dotfiles "ignore": 404, passed on
				next(nil)
				return nil
			}
		}
		full := filepath.Join(dir, filepath.FromSlash(decoded))
		hasTrailingSlash := strings.HasSuffix(sendPath, "/")
		if hasTrailingSlash {
			// sendIndex: index.html
			full = filepath.Join(full, "index.html")
			info, err := os.Stat(full)
			if err != nil || info.IsDir() {
				next(nil)
				return nil
			}
			return serveStaticFile(req, res, full, info)
		}
		info, err := os.Stat(full)
		if err != nil {
			next(nil)
			return nil
		}
		if info.IsDir() {
			redirectDirectory(req, res, original)
			return nil
		}
		return serveStaticFile(req, res, full, info)
	}
}

var upPathRe = regexp.MustCompile(`(?:^|[\\/])\.\.(?:[\\/]|$)`)

// redirectDirectory mirrors serve-static's createRedirectDirectoryListener.
func redirectDirectory(req *MedusaRequest, res *MedusaResponse, originalPath string) {
	loc := collapseLeadingSlashes(originalPath + "/")
	if req.URL.RawQuery != "" || req.URL.ForceQuery {
		loc += "?" + req.URL.RawQuery
	}
	doc := "<!DOCTYPE html>\n<html lang=\"en\">\n<head>\n<meta charset=\"utf-8\">\n<title>Redirecting</title>\n</head>\n<body>\n<pre>" +
		"Redirecting to " + escapeHTML(loc) + "</pre>\n</body>\n</html>\n"
	h := res.Header()
	h.Set("Content-Type", "text/html; charset=UTF-8")
	h.Set("Content-Length", strconv.Itoa(len(doc)))
	h.Set("Content-Security-Policy", "default-src 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Location", loc)
	res.writeRaw(301, []byte(doc))
}

func collapseLeadingSlashes(s string) string {
	i := 0
	for i < len(s) && s[i] == '/' {
		i++
	}
	if i > 1 {
		return "/" + s[i:]
	}
	return s
}

// StaticFilesContentSecurityPolicy mirrors STATIC_FILES_CONTENT_SECURITY_POLICY:
// uploaded files are served sandboxed.
const StaticFilesContentSecurityPolicy = "default-src 'none'; style-src 'unsafe-inline'; sandbox"

func serveStaticFile(req *MedusaRequest, res *MedusaResponse, full string, info os.FileInfo) error {
	f, err := os.Open(full)
	if err != nil {
		return err
	}
	defer f.Close()
	w := res.Handoff()
	h := w.Header()
	// next to the policy of the security headers, when there is one
	h.Add("Content-Security-Policy", StaticFilesContentSecurityPolicy)
	h.Set("Accept-Ranges", "bytes")
	h.Set("Cache-Control", "public, max-age=0")
	// etag(stat): W/"<size hex>-<mtime ms hex>"
	h.Set("ETag", fmt.Sprintf(`W/"%x-%x"`, info.Size(), info.ModTime().UnixMilli()))
	h.Set("Content-Type", sendContentType(info.Name()))
	nethttp.ServeContent(w, req.Request, info.Name(), info.ModTime(), f)
	res.end()
	return nil
}

// sendContentType mirrors send's Content-Type: mime.contentType(ext) of
// mime-types 3, application/octet-stream for unknown extensions.
func sendContentType(name string) string {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
	if t, ok := sendContentTypes[ext]; ok && t != "" {
		return t
	}
	return "application/octet-stream"
}
