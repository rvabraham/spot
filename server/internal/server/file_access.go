package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

type ServerAppleGrantFileAccessOutput struct {
	Files []FileAccessResult `json:"files"`
}

func (s *Server) registerFileAccess() {
	s.router.methods["server.apple.grant_file_access"] = apiMethod{local: true, handler: typedHandler(s.serverAppleGrantFileAccess)}
}

func AppleGrantFileAccess(ctx context.Context, in ServerAppleGrantFileAccessInput) (ServerAppleGrantFileAccessOutput, error) {
	return (&Server{}).serverAppleGrantFileAccess(ctx, in)
}

type fileAccessBackend struct {
	canRead func(string) error
	consume func(string) error
}

type ServerAppleGrantFileAccessInput struct {
	Files json.RawMessage `json:"files"`
}

type fileAccessItem struct {
	Path  *string `json:"path"`
	Token string  `json:"token"`
}

type FileAccessResult struct {
	Path    string `json:"path"`
	Access  string `json:"access"`
	Message string `json:"message,omitempty"`
}

func (s *Server) serverAppleGrantFileAccess(_ context.Context, req ServerAppleGrantFileAccessInput) (ServerAppleGrantFileAccessOutput, error) {
	if req.Files == nil {
		return ServerAppleGrantFileAccessOutput{}, errors.New("bad_request: files is required")
	}
	var files []fileAccessItem
	decoder := json.NewDecoder(bytes.NewReader(req.Files))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&files); err != nil || len(files) > 256 {
		return ServerAppleGrantFileAccessOutput{}, errors.New("bad_request: files must be an array of at most 256 paths")
	}
	result := make([]FileAccessResult, 0, len(files))
	for _, file := range files {
		if file.Path == nil {
			return ServerAppleGrantFileAccessOutput{}, errors.New("bad_request: path is required")
		}
		result = append(result, s.grantFileAccess(*file.Path, file.Token))
	}
	return ServerAppleGrantFileAccessOutput{Files: result}, nil
}

// ? The default backend does not consume sandbox tokens.
func (s *Server) grantFileAccess(path, token string) FileAccessResult {
	result := FileAccessResult{Path: path, Access: "denied"}
	if !filepath.IsAbs(path) {
		result.Message = "expected an absolute path"
		return result
	}
	probe := s.fileAccess.canRead
	if probe == nil {
		probe = probeReadable
	}
	if err := probe(path); err == nil {
		result.Access = "readable"
		return result
	} else {
		result.Message = err.Error()
	}
	if token != "" && s.fileAccess.consume != nil {
		if s.fileAccess.consume(token) == nil && probe(path) == nil {
			result.Access, result.Message = "granted", ""
		}
	}
	return result
}

func probeReadable(path string) error {
	info, err := os.Stat(path)
	if err != nil || !(info.Mode().IsRegular() || info.IsDir()) {
		return errors.New("path is unavailable or not a regular file or directory")
	}
	f, err := openAccessProbe(path)
	if err != nil {
		return errors.New("path is not readable")
	}
	_ = f.Close()
	return nil
}
