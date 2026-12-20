package cliupdate

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
)

func extractVerifiedBinary(archivePath, assetName, expectedBinary, targetDir string, mode os.FileMode) (string, error) {
	if strings.HasSuffix(assetName, ".zip") {
		return extractFromZip(archivePath, expectedBinary, targetDir, mode)
	}
	return extractFromTarGz(archivePath, expectedBinary, targetDir, mode)
}

func extractFromTarGz(archivePath, expectedBinary, targetDir string, mode os.FileMode) (string, error) {
	f, err := os.Open(archivePath) //nolint:gosec // G304: opens verified temporary release archive downloaded by updater
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return "", fmt.Errorf("open gzip stream: %w", err)
	}
	defer func() { _ = gz.Close() }()

	tr := tar.NewReader(gz)
	var stagedPath string
	cleanupOnErr := true
	defer func() {
		if cleanupOnErr && stagedPath != "" {
			_ = os.Remove(stagedPath)
		}
	}()

	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", fmt.Errorf("read tar entry: %w", err)
		}
		if isTarMetadataHeader(hdr.Typeflag) {
			continue
		}
		pathOut, err := extractTarBinaryEntry(hdr, tr, expectedBinary, targetDir, mode, stagedPath != "")
		if err != nil {
			return "", err
		}
		stagedPath = pathOut
	}

	if stagedPath == "" {
		return "", fmt.Errorf("archive did not contain expected binary %q", expectedBinary)
	}
	cleanupOnErr = false
	return stagedPath, nil
}

func isTarMetadataHeader(typeflag byte) bool {
	return typeflag == tar.TypeXHeader || typeflag == tar.TypeXGlobalHeader || typeflag == tar.TypeGNULongName
}

func extractTarBinaryEntry(
	hdr *tar.Header,
	tr io.Reader,
	expectedBinary, targetDir string,
	mode os.FileMode,
	alreadyFound bool,
) (string, error) {
	cleanName, ok := validateSingleArchiveEntry(hdr.Name, expectedBinary)
	if !ok {
		return "", fmt.Errorf("unexpected or unsafe tar entry %q", hdr.Name)
	}
	if hdr.Typeflag != tar.TypeReg {
		return "", fmt.Errorf("refusing non-regular tar entry %q (type=%v)", cleanName, hdr.Typeflag)
	}
	if alreadyFound {
		return "", fmt.Errorf("archive contains duplicate %q entry", expectedBinary)
	}
	if hdr.Size < 0 || hdr.Size > maxBinaryBytes {
		return "", fmt.Errorf("binary entry %q size %d exceeds limit", cleanName, hdr.Size)
	}
	return writeStagedBinary(targetDir, tr, mode)
}

func extractFromZip(archivePath, expectedBinary, targetDir string, mode os.FileMode) (string, error) {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return "", fmt.Errorf("open zip archive: %w", err)
	}
	defer func() { _ = zr.Close() }()

	var stagedPath string
	cleanupOnErr := true
	defer func() {
		if cleanupOnErr && stagedPath != "" {
			_ = os.Remove(stagedPath)
		}
	}()

	for _, zf := range zr.File {
		pathOut, err := extractZipBinaryEntry(zf, expectedBinary, targetDir, mode, stagedPath != "")
		if err != nil {
			return "", err
		}
		stagedPath = pathOut
	}
	if stagedPath == "" {
		return "", fmt.Errorf("zip archive did not contain expected binary %q", expectedBinary)
	}
	cleanupOnErr = false
	return stagedPath, nil
}

func extractZipBinaryEntry(
	zf *zip.File,
	expectedBinary, targetDir string,
	mode os.FileMode,
	alreadyFound bool,
) (string, error) {
	cleanName, ok := validateSingleArchiveEntry(zf.Name, expectedBinary)
	if !ok {
		return "", fmt.Errorf("unexpected or unsafe zip entry %q", zf.Name)
	}
	if !zf.Mode().IsRegular() {
		return "", fmt.Errorf("refusing non-regular zip entry %q", cleanName)
	}
	if alreadyFound {
		return "", fmt.Errorf("archive contains duplicate %q entry", expectedBinary)
	}
	if zf.UncompressedSize64 > maxBinaryBytes {
		return "", fmt.Errorf("binary entry %q size %d exceeds limit", cleanName, zf.UncompressedSize64)
	}
	rc, err := zf.Open()
	if err != nil {
		return "", err
	}
	stagedPath, writeErr := writeStagedBinary(targetDir, rc, mode)
	closeErr := rc.Close()
	if writeErr != nil {
		return "", writeErr
	}
	if closeErr != nil {
		_ = os.Remove(stagedPath)
		return "", closeErr
	}
	return stagedPath, nil
}

func validateSingleArchiveEntry(rawName, expectedBinary string) (string, bool) {
	normalized := strings.ReplaceAll(rawName, "\\", "/")
	if strings.HasPrefix(normalized, "/") || strings.Contains(normalized, "..") {
		return "", false
	}
	cleaned := path.Clean(strings.TrimPrefix(normalized, "./"))
	if cleaned != expectedBinary {
		return "", false
	}
	return cleaned, true
}

func writeStagedBinary(targetDir string, r io.Reader, mode os.FileMode) (string, error) {
	tmp, err := os.CreateTemp(targetDir, ".mergerail-update-*")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	n, err := io.Copy(tmp, io.LimitReader(r, maxBinaryBytes+1))
	if err != nil {
		cleanup()
		return "", err
	}
	if n == 0 {
		cleanup()
		return "", errors.New("extracted binary is empty")
	}
	if n > maxBinaryBytes {
		cleanup()
		return "", fmt.Errorf("extracted binary exceeds %d byte safety limit", maxBinaryBytes)
	}
	if err := tmp.Chmod(mode); err != nil {
		cleanup()
		return "", err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	return tmpPath, nil
}
