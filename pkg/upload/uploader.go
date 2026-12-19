package upload

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/EbadiDev/anahix-server/internal/types"
)

const (
	MaxFileSize     = 10 * 1024 * 1024 // 10MB
	UploadDirectory = "uploads/tickets"
)

var allowedExtensions = map[string]bool{
	".png":  true,
	".jpg":  true,
	".jpeg": true,
	".webp": true,
	".gif":  true,
	".pdf":  true,
	".txt":  true,
	".log":  true,
	".zip":  true,
}

var imageExtensions = map[string]bool{
	".png":  true,
	".jpg":  true,
	".jpeg": true,
	".webp": true,
	".gif":  true,
}

var videoExtensions = map[string]bool{
	".mp4":  true,
	".webm": true,
	".mov":  true,
	".ogg":  true,
	".m4v":  true,
}

const (
	MaxMediaImageSize = 15 * 1024 * 1024  // 15MB for images
	MaxMediaVideoSize = 100 * 1024 * 1024 // 100MB for video tutorials
)

func allowedDetectedMime(ext, detected string) bool {
	switch ext {
	case ".png":
		return detected == "image/png"
	case ".jpg", ".jpeg":
		return detected == "image/jpeg"
	case ".webp":
		return detected == "image/webp" || detected == "application/octet-stream"
	case ".gif":
		return detected == "image/gif"
	case ".pdf":
		return detected == "application/pdf"
	case ".zip":
		return detected == "application/zip" || detected == "application/x-zip-compressed" || detected == "application/octet-stream"
	case ".txt", ".log":
		return strings.HasPrefix(detected, "text/") || detected == "application/octet-stream"
	case ".mp4":
		return detected == "video/mp4"
	case ".webm":
		return detected == "video/webm" || detected == "application/octet-stream"
	case ".mov":
		return detected == "video/quicktime" || detected == "application/octet-stream"
	case ".ogg":
		return strings.HasPrefix(detected, "audio/ogg") || strings.HasPrefix(detected, "video/ogg") || detected == "application/ogg" || detected == "application/octet-stream"
	case ".m4v":
		return detected == "video/mp4" || detected == "video/x-m4v" || detected == "application/octet-stream"
	default:
		return false
	}
}

// validateContent sniffs the uploaded bytes and ensures the real MIME type
// matches the claimed extension. It rewinds the reader for copying.
func validateContent(src multipart.File, ext string) (string, error) {
	head := make([]byte, 512)
	n, _ := src.Read(head)
	if seeker, ok := src.(io.Seeker); ok {
		_, _ = seeker.Seek(0, io.SeekStart)
	}
	detected := http.DetectContentType(head[:n])
	if !allowedDetectedMime(ext, detected) {
		return "", errors.New("نوع محتوای فایل با پسوند آن مطابقت ندارد")
	}
	return detected, nil
}

func copyWithLimit(dst *os.File, src io.Reader, max int64) (int64, error) {
	return io.Copy(dst, io.LimitReader(src, max+1))
}

// SaveTicketAttachment validates and stores an uploaded ticket file
func SaveTicketAttachment(fileHeader *multipart.FileHeader) (*types.UploadAttachmentResponse, error) {
	if fileHeader == nil {
		return nil, errors.New("فایلی ارسال نشده است")
	}

	if fileHeader.Size > MaxFileSize {
		return nil, fmt.Errorf("حجم فایل نباید بیشتر از ۱۰ مگابایت باشد (حجم فایل شما: %.1f مگابایت)", float64(fileHeader.Size)/(1024*1024))
	}

	ext := strings.ToLower(filepath.Ext(fileHeader.Filename))
	if !allowedExtensions[ext] {
		return nil, errors.New("فرمت فایل مجاز نیست (فرمت‌های مجاز: عکس، PDF، TXT، LOG، ZIP)")
	}

	// Ensure destination directory exists
	if err := os.MkdirAll(UploadDirectory, 0755); err != nil {
		return nil, fmt.Errorf("خطا در ایجاد پوشه ذخیره‌سازی: %w", err)
	}

	// Validate actual content type before writing anything to disk
	src, err := fileHeader.Open()
	if err != nil {
		return nil, fmt.Errorf("خطا در باز کردن فایل ارسالی: %w", err)
	}
	defer src.Close()
	mimeType, err := validateContent(src, ext)
	if err != nil {
		return nil, err
	}

	// Generate safe random unique filename
	randomBytes := make([]byte, 8)
	if _, err := rand.Read(randomBytes); err != nil {
		return nil, fmt.Errorf("خطا در تولید نام فایل: %w", err)
	}
	uniqueFileName := fmt.Sprintf("%d_%s%s", time.Now().Unix(), hex.EncodeToString(randomBytes), ext)
	dstPath := filepath.Join(UploadDirectory, uniqueFileName)

	dst, err := os.OpenFile(dstPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, fmt.Errorf("خطا در ایجاد فایل روی دیسک: %w", err)
	}
	written, err := copyWithLimit(dst, src, MaxFileSize)
	closeErr := dst.Close()
	if err != nil {
		_ = os.Remove(dstPath)
		return nil, fmt.Errorf("خطا در ذخیره‌سازی فایل: %w", err)
	}
	if closeErr != nil {
		_ = os.Remove(dstPath)
		return nil, fmt.Errorf("خطا در ذخیره‌سازی فایل: %w", closeErr)
	}
	if written > MaxFileSize {
		_ = os.Remove(dstPath)
		return nil, errors.New("حجم فایل بیش از حد مجاز است")
	}

	return &types.UploadAttachmentResponse{
		ID:       uniqueFileName,
		FileName: fileHeader.Filename,
		FileURL:  "/uploads/tickets/" + uniqueFileName,
		FileSize: written,
		MimeType: mimeType,
		IsImage:  imageExtensions[ext],
	}, nil
}

const MediaUploadDirectory = "uploads/media"

// SaveMediaImage is kept for backward compatibility and routes to SaveMediaFile
func SaveMediaImage(fileHeader *multipart.FileHeader) (*types.UploadAttachmentResponse, error) {
	return SaveMediaFile(fileHeader)
}

// SaveMediaFile validates and stores uploaded images and videos for articles, guides, and products
func SaveMediaFile(fileHeader *multipart.FileHeader) (*types.UploadAttachmentResponse, error) {
	if fileHeader == nil {
		return nil, errors.New("فایلی ارسال نشده است")
	}

	ext := strings.ToLower(filepath.Ext(fileHeader.Filename))
	isImg := imageExtensions[ext]
	isVideo := videoExtensions[ext]

	if !isImg && !isVideo {
		return nil, errors.New("فرمت فایل مجاز نیست (فرمت‌های مجاز: PNG, JPG, JPEG, WEBP, GIF, MP4, WEBM, MOV, OGG)")
	}

	maxAllowed := int64(MaxMediaImageSize)
	if isVideo {
		maxAllowed = MaxMediaVideoSize
	}

	if fileHeader.Size > maxAllowed {
		if isVideo {
			return nil, fmt.Errorf("حجم ویدیوی آموزشی نباید بیشتر از ۱۰۰ مگابایت باشد (حجم فایل: %.1f مگابایت)", float64(fileHeader.Size)/(1024*1024))
		}
		return nil, fmt.Errorf("حجم تصویر نباید بیشتر از ۱۵ مگابایت باشد (حجم فایل: %.1f مگابایت)", float64(fileHeader.Size)/(1024*1024))
	}

	if err := os.MkdirAll(MediaUploadDirectory, 0755); err != nil {
		return nil, fmt.Errorf("خطا در ایجاد پوشه ذخیره‌سازی: %w", err)
	}

	src, err := fileHeader.Open()
	if err != nil {
		return nil, fmt.Errorf("خطا در باز کردن فایل ارسالی: %w", err)
	}
	defer src.Close()
	mimeType, err := validateContent(src, ext)
	if err != nil {
		return nil, err
	}
	if isImg && !strings.HasPrefix(mimeType, "image/") {
		return nil, errors.New("فایل تصویری نامعتبر است")
	}
	if isVideo && !strings.HasPrefix(mimeType, "video/") && mimeType != "application/octet-stream" {
		return nil, errors.New("فایل ویدیویی نامعتبر است")
	}

	randomBytes := make([]byte, 8)
	if _, err := rand.Read(randomBytes); err != nil {
		return nil, fmt.Errorf("خطا در تولید نام فایل: %w", err)
	}
	prefix := "media_"
	if isVideo {
		prefix = "video_"
	}
	uniqueFileName := fmt.Sprintf("%s%d_%s%s", prefix, time.Now().Unix(), hex.EncodeToString(randomBytes), ext)
	dstPath := filepath.Join(MediaUploadDirectory, uniqueFileName)

	dst, err := os.OpenFile(dstPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, fmt.Errorf("خطا در ایجاد فایل: %w", err)
	}
	written, err := copyWithLimit(dst, src, maxAllowed)
	closeErr := dst.Close()
	if err != nil {
		_ = os.Remove(dstPath)
		return nil, fmt.Errorf("خطا در ذخیره‌سازی: %w", err)
	}
	if closeErr != nil {
		_ = os.Remove(dstPath)
		return nil, fmt.Errorf("خطا در ذخیره‌سازی: %w", closeErr)
	}
	if written > maxAllowed {
		_ = os.Remove(dstPath)
		return nil, errors.New("حجم فایل بیش از حد مجاز است")
	}

	return &types.UploadAttachmentResponse{
		ID:       uniqueFileName,
		FileName: fileHeader.Filename,
		FileURL:  "/uploads/media/" + uniqueFileName,
		FileSize: written,
		MimeType: mimeType,
		IsImage:  isImg,
		IsVideo:  isVideo,
	}, nil
}

const TicketURLPrefix = "/uploads/tickets/"

// NormalizeTicketURL strips query strings/signature params from a stored ticket URL.
func NormalizeTicketURL(fileURL string) string {
	u := strings.TrimSpace(fileURL)
	if i := strings.Index(u, "?"); i >= 0 {
		u = u[:i]
	}
	if i := strings.Index(u, "#"); i >= 0 {
		u = u[:i]
	}
	return u
}

func signTicketName(filename, secret string, exp int64) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(filename + "|" + strconv.FormatInt(exp, 10)))
	return hex.EncodeToString(mac.Sum(nil))
}

// SignTicketURL appends an HMAC expiry signature to a ticket attachment URL.
func SignTicketURL(fileURL, secret string, ttl time.Duration) string {
	clean := NormalizeTicketURL(fileURL)
	if !strings.HasPrefix(clean, TicketURLPrefix) || strings.TrimSpace(secret) == "" {
		return clean
	}
	filename := strings.TrimPrefix(clean, TicketURLPrefix)
	exp := time.Now().Add(ttl).Unix()
	sig := signTicketName(filename, secret, exp)
	return clean + "?exp=" + strconv.FormatInt(exp, 10) + "&sig=" + sig
}

// VerifyTicketRequest validates the expiry + HMAC signature of a ticket file request.
func VerifyTicketRequest(requestPath, secret string, query url.Values) bool {
	if !strings.HasPrefix(requestPath, TicketURLPrefix) || strings.TrimSpace(secret) == "" {
		return false
	}
	filename := strings.TrimPrefix(requestPath, TicketURLPrefix)
	filename = strings.TrimPrefix(filename, "/")
	if filename == "" || strings.Contains(filename, "/") || strings.Contains(filename, "..") {
		return false
	}
	exp, err := strconv.ParseInt(query.Get("exp"), 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return false
	}
	expected := signTicketName(filename, secret, exp)
	provided := query.Get("sig")
	return len(provided) == len(expected) && hmac.Equal([]byte(provided), []byte(expected))
}

// SignedTicketResponse returns a response with a signed ticket URL.
func SignedTicketResponse(resp *types.UploadAttachmentResponse, secret string, ttl time.Duration) *types.UploadAttachmentResponse {
	if resp == nil {
		return nil
	}
	resp.FileURL = SignTicketURL(resp.FileURL, secret, ttl)
	return resp
}
