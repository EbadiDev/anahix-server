package public

import (
	"context"
	"github.com/EbadiDev/anahix-server/internal/types"
	"testing"
)

func TestVerifiedProfilePhone(t *testing.T) {
	svc := setupTestDB(t)
	l := NewCustomerAuthLogic(context.Background(), svc)
	register := func(email, phone string) (*types.VerifyOTPResponse, error) {
		return l.RegisterWithPassword(&types.RegisterWithPasswordRequest{Email: email, Password: "testing123", Phone: phone})
	}
	const phone = "09123456789"
	if _, err := register("unverified@example.org", phone); err == nil {
		t.Fatal("password registration accepted unverified phone")
	}
	first, err := register("first@example.org", "")
	if err != nil {
		t.Fatal(err)
	}
	second, err := register("second@example.org", "")
	if err != nil {
		t.Fatal(err)
	}
	send := &types.SendOTPRequest{Mobile: phone}
	id := first.Customer.ID
	if _, err = l.SendProfileOTP(id, send); err != nil {
		t.Fatal(err)
	}
	var code string
	if err = svc.DB.Table("otp_verifications").Where("customer_id = ?", id).Select("code").Row().Scan(&code); err != nil {
		t.Fatal(err)
	}
	verify := &types.VerifyOTPRequest{Mobile: phone, Code: code}
	if _, err = l.VerifyOTP(verify); err == nil {
		t.Fatal("profile code usable for login")
	}
	if _, err = l.VerifyProfileOTP(second.Customer.ID, verify); err == nil {
		t.Fatal("profile code usable by another user")
	}
	profile, err := l.VerifyProfileOTP(id, verify)
	if err != nil {
		t.Fatal(err)
	}
	if profile.Phone != phone || !profile.PhoneVerified || profile.ID != id || profile.Email != first.Customer.Email {
		t.Fatal("wrong profile after verification")
	}
	if _, err = l.VerifyProfileOTP(id, verify); err == nil {
		t.Fatal("OTP replay")
	}
	if _, err = l.SendProfileOTP(second.Customer.ID, send); err == nil {
		t.Fatal("duplicate phone accepted")
	}
	if err = svc.DB.Exec("UPDATE system SET value = ? WHERE key = ?", "false", "sms_enabled").Error; err != nil {
		t.Fatal(err)
	}
	if _, err = l.SendOTP(&types.SendOTPRequest{Mobile: "09121111111"}); err == nil {
		t.Fatal("disabled SMS accepted")
	}
}
