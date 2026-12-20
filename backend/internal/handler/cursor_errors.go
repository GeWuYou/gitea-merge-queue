package handler

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"

	"github.com/GeWuYou/mergerail/internal/api/generated"
	"github.com/GeWuYou/mergerail/internal/diagnostics"
	"github.com/GeWuYou/mergerail/internal/httpresponse"
	"github.com/GeWuYou/mergerail/internal/pagination"
)

func buildErrorResponse(ctx context.Context, code, message string, details ...generated.ErrorDetail) generated.ErrorResponse {
	resp := generated.ErrorResponse{
		Code:       code,
		Message:    message,
		MessageKey: strPtrOrNil(httpresponse.MessageKeyForCode(code)),
		RequestID:  strPtrOrNil(diagnostics.RequestID(ctx)),
	}
	if len(details) > 0 {
		cp := append([]generated.ErrorDetail(nil), details...)
		resp.Details = &cp
	}
	return resp
}

func cursorErrorResponse(ctx context.Context, err error) generated.ErrorResponse {
	code := "invalid_cursor"
	msg := "invalid or tampered pagination cursor"
	if errors.Is(err, pagination.ErrCursorFilterMismatch) {
		code = "cursor_filter_mismatch"
		msg = "pagination cursor does not match the active query filters"
	}
	httpresponse.RecordRejection(ctx, code, err)
	key := httpresponse.MessageKeyForCode(code)
	return buildErrorResponse(ctx, code, msg, generated.ErrorDetail{
		Location:   generated.Query,
		Path:       "cursor",
		Code:       code,
		Message:    msg,
		MessageKey: strPtrOrNil(key),
	})
}

func (s *Server) cursorHMACSecret(ctx context.Context) []byte {
	s.cursorKeyOnce.Do(func() {
		if s.store != nil {
			secretHex, err := s.store.GetOrCreateSystemSecret(ctx, "cursor_hmac_key", func() (string, error) {
				buf := make([]byte, 32)
				if _, rErr := rand.Read(buf); rErr != nil {
					return "", rErr
				}
				return hex.EncodeToString(buf), nil
			})
			if err == nil && secretHex != "" {
				if decoded, dErr := hex.DecodeString(secretHex); dErr == nil && len(decoded) >= 16 {
					s.cursorKey = decoded
					return
				}
				s.cursorKey = []byte(secretHex)
				return
			}
		}
		buf := make([]byte, 32)
		_, _ = rand.Read(buf)
		s.cursorKey = buf
	})
	return s.cursorKey
}
