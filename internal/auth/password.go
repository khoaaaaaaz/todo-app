package auth

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
)

const (
	// DefaultPBKDF2Iterations theo khuyến nghị OWASP cho PBKDF2-HMAC-SHA256.
	DefaultPBKDF2Iterations = 600_000
	saltByteLength          = 16
	derivedKeyByteLength    = 32
)

// HashPassword sinh salt ngẫu nhiên 16 byte từ crypto/rand và băm mật khẩu bằng PBKDF2-SHA256 (600.000 vòng).
// Trả về cặp (hashHex, saltHex) để lưu vào cột password_hash và salt trong database.
func HashPassword(password string) (hashHex string, saltHex string, err error) {
	return hashPasswordWithIterations(password, DefaultPBKDF2Iterations)
}

// VerifyPassword kiểm tra mật khẩu người dùng nhập có khớp với hashHex & saltHex lưu trong DB hay không.
// Luôn dùng subtle.ConstantTimeCompare để chống tấn công đo thời gian (timing attack).
func VerifyPassword(password, hashHex, saltHex string) bool {
	return verifyPasswordWithIterations(password, hashHex, saltHex, DefaultPBKDF2Iterations)
}

func hashPasswordWithIterations(password string, iterations int) (string, string, error) {
	salt := make([]byte, saltByteLength)
	if _, err := rand.Read(salt); err != nil {
		return "", "", fmt.Errorf("không thể sinh salt ngẫu nhiên: %w", err)
	}

	derived, err := pbkdf2.Key(sha256.New, password, salt, iterations, derivedKeyByteLength)
	if err != nil {
		return "", "", fmt.Errorf("không thể băm mật khẩu: %w", err)
	}

	return hex.EncodeToString(derived), hex.EncodeToString(salt), nil
}

func verifyPasswordWithIterations(password, hashHex, saltHex string, iterations int) bool {
	expectedHash, err := hex.DecodeString(hashHex)
	if err != nil || len(expectedHash) == 0 {
		return false
	}

	salt, err := hex.DecodeString(saltHex)
	if err != nil || len(salt) == 0 {
		return false
	}

	derived, err := pbkdf2.Key(sha256.New, password, salt, iterations, len(expectedHash))
	if err != nil {
		return false
	}

	return subtle.ConstantTimeCompare(derived, expectedHash) == 1
}

// HashToken băm token phiên đăng nhập bằng SHA-256 (dạng hex) để chỉ lưu giá trị băm trong DB,
// không bao giờ lưu token gốc dạng plaintext.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
