package abflow

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"html/template"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	maxImageBytes  = 8 << 20
	maxImageSide   = 8192
	maxImagePixels = 12_000_000
)

func reportImage(path string) (template.URL, error) {
	if !filepath.IsAbs(path) || strings.HasPrefix(filepath.ToSlash(path), "//") {
		return "", fmt.Errorf("ローカルファイルの絶対パスを指定してください")
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("通常ファイルを指定してください")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	current, err := f.Stat()
	if err != nil || !os.SameFile(info, current) {
		return "", fmt.Errorf("読み込み中にファイルが変更されました")
	}
	if current.Size() > maxImageBytes {
		return "", fmt.Errorf("ファイルサイズを 8 MiB 以下にしてください")
	}
	// Check the dimensions and decode from the same bounded snapshot.
	data, err := io.ReadAll(io.LimitReader(f, maxImageBytes+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxImageBytes {
		return "", fmt.Errorf("ファイルサイズを 8 MiB 以下にしてください")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "png" && format != "jpeg") {
		return "", fmt.Errorf("PNG または JPEG の画像を指定してください")
	}
	if cfg.Width > maxImageSide || cfg.Height > maxImageSide || cfg.Width*cfg.Height > maxImagePixels {
		return "", fmt.Errorf("各辺を 8,192 ピクセル以下、総画素数を 1,200 万以下にしてください")
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return "", fmt.Errorf("画像をデコードできませんでした: %w", err)
	}

	// Only freshly encoded pixels and a fixed image MIME type can reach src.
	var encoded bytes.Buffer
	prefix := "data:image/png;base64,"
	if format == "jpeg" {
		prefix = "data:image/jpeg;base64,"
		err = jpeg.Encode(&encoded, img, &jpeg.Options{Quality: 90})
	} else {
		err = png.Encode(&encoded, img)
	}
	if err != nil {
		return "", err
	}
	return template.URL(prefix + base64.StdEncoding.EncodeToString(encoded.Bytes())), nil
}
