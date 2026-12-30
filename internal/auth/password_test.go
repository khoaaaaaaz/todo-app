package auth

import (
	"testing"
)

func TestHashAndVerifyPassword(t *testing.T) {
	const password = "MatKhau@2026_TiếngViệt"

	hash1, salt1, err := HashPassword(password)
	if err != nil {
		t.Fatalf("HashPassword() lần 1 lỗi = %v", err)
	}
	if len(salt1) != saltByteLength*2 {
		t.Errorf("độ dài salt hex = %d; mong muốn %d (16 byte)", len(salt1), saltByteLength*2)
	}
	if len(hash1) != derivedKeyByteLength*2 {
		t.Errorf("độ dài hash hex = %d; mong muốn %d (32 byte)", len(hash1), derivedKeyByteLength*2)
	}

	// Băm lại cùng một mật khẩu phải sinh salt và hash hoàn toàn khác nhau.
	hash2, salt2, err := HashPassword(password)
	if err != nil {
		t.Fatalf("HashPassword() lần 2 lỗi = %v", err)
	}
	if salt1 == salt2 {
		t.Error("hai lần HashPassword() lại sinh trùng salt")
	}
	if hash1 == hash2 {
		t.Error("hai lần HashPassword() lại sinh trùng hash")
	}

	if !VerifyPassword(password, hash1, salt1) {
		t.Error("VerifyPassword() phải trả true với đúng mật khẩu")
	}
	if !VerifyPassword(password, hash2, salt2) {
		t.Error("VerifyPassword() phải trả true với cặp hash/salt lần 2")
	}
	if VerifyPassword("SaiMatKhau123", hash1, salt1) {
		t.Error("VerifyPassword() phải trả false với sai mật khẩu")
	}
	if VerifyPassword(password, hash1, salt2) {
		t.Error("VerifyPassword() phải trả false khi ghép sai salt")
	}
}

func TestVerifyPassword_InvalidStoredValues(t *testing.T) {
	hash, salt, err := hashPasswordWithIterations("12345678", 1000)
	if err != nil {
		t.Fatalf("hashPasswordWithIterations() lỗi = %v", err)
	}

	tests := []struct {
		name    string
		hashHex string
		saltHex string
	}{
		{name: "hash rỗng", hashHex: "", saltHex: salt},
		{name: "salt rỗng", hashHex: hash, saltHex: ""},
		{name: "hash không phải hex", hashHex: "zzz-not-hex", saltHex: salt},
		{name: "salt không phải hex", hashHex: hash, saltHex: "zzz-not-hex"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if verifyPasswordWithIterations("12345678", tc.hashHex, tc.saltHex, 1000) {
				t.Errorf("VerifyPassword(%q, %q) phải trả false", tc.hashHex, tc.saltHex)
			}
		})
	}
}

func TestHashToken(t *testing.T) {
	h1 := HashToken("token-abc")
	h2 := HashToken("token-abc")
	h3 := HashToken("token-xyz")

	if len(h1) != 64 {
		t.Errorf("độ dài SHA-256 hex = %d; mong muốn 64", len(h1))
	}
	if h1 != h2 {
		t.Error("HashToken() phải có tính tất định cho cùng một token")
	}
	if h1 == h3 {
		t.Error("hai token khác nhau không được cho cùng SHA-256")
	}
	if h1 == "token-abc" {
		t.Error("HashToken() không được trả nguyên token gốc")
	}
}
