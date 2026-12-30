package public

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/EbadiDev/anahix-server/internal/logic/provider/smsir"
	"github.com/EbadiDev/anahix-server/internal/middleware"
	"github.com/EbadiDev/anahix-server/internal/model"
	"github.com/EbadiDev/anahix-server/internal/svc"
	"github.com/EbadiDev/anahix-server/internal/types"
	"github.com/EbadiDev/anahix-server/pkg/xerr"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

var mobileRegex = regexp.MustCompile(`^09[0-9]{9}$`)

type CustomerAuthLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewCustomerAuthLogic(ctx context.Context, svcCtx *svc.ServiceContext) *CustomerAuthLogic {
	return &CustomerAuthLogic{
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// SendOTP handles phone validation, rate-limiting, code generation, and SMS.ir dispatch
func (l *CustomerAuthLogic) SendOTP(req *types.SendOTPRequest) (*types.SendOTPResponse, error) {
	return l.sendOTP(req, "")
}

func (l *CustomerAuthLogic) sendOTP(req *types.SendOTPRequest, customerID string) (*types.SendOTPResponse, error) {
	phone := smsir.NormalizeMobile(req.Mobile)
	if !mobileRegex.MatchString(phone) || isSyntheticPhone(phone) {
		return nil, xerr.NewErrMsg("شماره موبایل وارد شده معتبر نمی‌باشد (فرمت صحیح: ۰۹xxxxxxxxx)")
	}

	// 1. Check 60s cooldown
	var recentOTP model.OTPVerification
	cooldownCutoff := time.Now().Add(-60 * time.Second)
	err := l.svcCtx.DB.WithContext(l.ctx).
		Where("phone = ? AND used = ? AND created_at > ?", phone, false, cooldownCutoff).
		Order("created_at desc").
		First(&recentOTP).Error

	if err == nil {
		elapsed := int(time.Since(recentOTP.CreatedAt).Seconds())
		remaining := 60 - elapsed
		if remaining < 1 {
			remaining = 1
		}
		return nil, xerr.NewErrMsg(fmt.Sprintf("لطفاً پیش از درخواست مجدد کد تایید، %d ثانیه شکیبا باشید", remaining))
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}

	// 2. Mark any older unused OTPs for this phone as used/invalidated
	l.svcCtx.DB.WithContext(l.ctx).
		Model(&model.OTPVerification{}).
		Where("phone = ? AND used = ?", phone, false).
		Update("used", true)

	// 3. Generate secure 5-digit code (10000 - 99999)
	n, err := rand.Int(rand.Reader, big.NewInt(90000))
	if err != nil {
		return nil, fmt.Errorf("failed to generate secure random code: %w", err)
	}
	code := fmt.Sprintf("%05d", n.Int64()+10000)

	// 4. Retrieve SMS.ir configuration from DB
	var settings []model.SystemSetting
	if err := l.svcCtx.DB.WithContext(l.ctx).Where("category = ?", "sms").Find(&settings).Error; err != nil {
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}
	enabled := false

	apiKey := ""
	templateID := 0
	for _, s := range settings {
		switch s.Key {
		case "sms_enabled":
			enabled, _ = strconv.ParseBool(strings.TrimSpace(s.Value))
		case "smsir_api_key":
			apiKey = strings.TrimSpace(s.Value)
		case "smsir_template_otp":
			cleaned := strings.Trim(s.Value, "'\" \t\r\n")
			if tid, err := strconv.Atoi(cleaned); err == nil && tid > 0 {
				templateID = tid
			}
		case "smsir_template_id":
			if templateID <= 0 {
				cleaned := strings.Trim(s.Value, "'\" \t\r\n")
				if tid, err := strconv.Atoi(cleaned); err == nil && tid > 0 {
					templateID = tid
				}
			}
		}
	}

	if !enabled || apiKey == "" || templateID <= 0 {
		return nil, xerr.NewErrMsg("ارسال پیامک در حال حاضر در دسترس نیست")
	}

	// 5. Send via SMS.ir client
	_, err = l.svcCtx.SMSIRClient.SendVerify(l.ctx, apiKey, phone, templateID, code)
	if err != nil {
		return nil, fmt.Errorf("خطا در ارسال پیامک تایید: %w", err)
	}

	// 6. Save OTP record (120s TTL)
	otp := model.OTPVerification{
		CustomerID: customerID,
		Phone:      phone,
		Code:       code,
		ExpiresAt:  time.Now().Add(120 * time.Second),
		Attempts:   0,
		Used:       false,
	}
	if err := l.svcCtx.DB.WithContext(l.ctx).Create(&otp).Error; err != nil {
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}

	return &types.SendOTPResponse{
		Sent:      true,
		Cooldown:  60,
		ExpiresIn: 120,
		Message:   "کد تایید ۵ رقمی به شماره موبایل شما ارسال شد",
	}, nil
}

// VerifyOTP validates the entered code and provisions or logs in the customer
func (l *CustomerAuthLogic) VerifyOTP(req *types.VerifyOTPRequest) (*types.VerifyOTPResponse, error) {
	phone := smsir.NormalizeMobile(req.Mobile)
	if err := l.consumeOTP(phone, req.Code, ""); err != nil {
		return nil, err
	}

	// 2. Find or create customer
	var customer model.Customer
	err := l.svcCtx.DB.WithContext(l.ctx).Where("phone = ?", phone).First(&customer).Error
	now := time.Now()
	isNew := false

	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			isNew = true
			customer = model.Customer{
				Phone: phone, PhoneVerified: true, AuthProvider: "phone",
				FullName:     "",
				BalanceToman: 0,
				IsActive:     true,
				LastLoginAt:  &now,
			}
			if err := l.svcCtx.DB.WithContext(l.ctx).Create(&customer).Error; err != nil {
				return nil, xerr.NewErrCode(xerr.DatabaseError)
			}
		} else {
			return nil, xerr.NewErrCode(xerr.DatabaseError)
		}
	} else {
		if !customer.IsActive {
			return nil, xerr.NewErrMsg("حساب کاربری شما مسدود شده است. با پشتیبانی تماس بگیرید")
		}
		if customer.FullName == "" || customer.FullName == "کاربر آناهیکس" {
			isNew = true
		}
		customer.LastLoginAt = &now
		customer.PhoneVerified = true
		if err := l.svcCtx.DB.WithContext(l.ctx).Model(&customer).Updates(map[string]any{"last_login_at": now, "phone_verified": true}).Error; err != nil {
			return nil, xerr.NewErrCode(xerr.DatabaseError)
		}
	}

	// 3. Generate JWT customer session token (30 days validity)
	secret := l.svcCtx.Config.JWT.AccessSecret
	token, err := middleware.GenerateCustomerToken(secret, customer.ID.String(), customer.Phone, 30)
	if err != nil {
		return nil, fmt.Errorf("خطا در ایجاد توکن ورود: %w", err)
	}

	return &types.VerifyOTPResponse{
		Token:    token,
		IsNew:    isNew,
		Customer: mapCustomerResponse(&customer),
	}, nil
}

var syntheticPhoneRegex = regexp.MustCompile(`^098[0-9a-fA-F]{8}$`)

func isSyntheticPhone(phone string) bool {
	return syntheticPhoneRegex.MatchString(phone)
}

func mapCustomerResponse(customer *model.Customer) types.CustomerProfileResponse {
	firstName := customer.FirstName
	lastName := customer.LastName
	if firstName == "" && lastName == "" && customer.FullName != "" {
		parts := strings.Fields(customer.FullName)
		if len(parts) == 1 {
			firstName = parts[0]
		} else if len(parts) > 1 {
			firstName = parts[0]
			lastName = strings.Join(parts[1:], " ")
		}
	}

	displayPhone := customer.Phone
	if isSyntheticPhone(displayPhone) {
		displayPhone = ""
	}

	isPhoneReal := displayPhone != ""
	emailVerified := customer.EmailVerified
	phoneVerified := customer.PhoneVerified && isPhoneReal
	authProvider := customer.AuthProvider
	if authProvider == "" {
		if customer.GoogleID != "" {
			authProvider = "google"
		} else if customer.GithubID != "" {
			authProvider = "github"
		} else if isPhoneReal {
			authProvider = "phone"
		} else {
			authProvider = "manual"
		}
	}

	return types.CustomerProfileResponse{
		ID:                   customer.ID.String(),
		Phone:                displayPhone,
		Mobile:               displayPhone,
		FirstName:            firstName,
		LastName:             lastName,
		FullName:             customer.FullName,
		Email:                customer.Email,
		AvatarURL:            customer.AvatarURL,
		BalanceToman:         customer.BalanceToman,
		Balance:              customer.BalanceToman,
		ReferralCode:         customer.ReferralCode,
		ReferralBalanceToman: customer.ReferralBalanceToman,
		IsActive:             customer.IsActive,
		IsAdmin:              customer.IsAdmin,
		EmailVerified:        emailVerified,
		PhoneVerified:        phoneVerified,
		AuthProvider:         authProvider,
		IsCorporate:          customer.IsCorporate,
		CompanyName:          customer.CompanyName,
		NationalID:           customer.NationalID,
		EconomicCode:         customer.EconomicCode,
		RegistrationNo:       customer.RegistrationNo,
		PostalCode:           customer.PostalCode,
		CompanyAddress:       customer.CompanyAddress,
		CompanyPhone:         customer.CompanyPhone,
		CreatedAt:            customer.CreatedAt,
	}
}

// GetMe returns current logged-in customer profile and wallet balance
func (l *CustomerAuthLogic) GetMe(customerIDStr string) (*types.CustomerProfileResponse, error) {
	custUUID, err := uuid.Parse(customerIDStr)
	if err != nil {
		return nil, xerr.NewErrMsg("شناسه مشتری نامعتبر است")
	}

	var customer model.Customer
	if err := l.svcCtx.DB.WithContext(l.ctx).First(&customer, "id = ?", custUUID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, xerr.NewErrMsg("حساب کاربری یافت نشد")
		}
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}

	resp := mapCustomerResponse(&customer)
	return &resp, nil
}

// UpdateProfile modifies editable fields for customer
func (l *CustomerAuthLogic) UpdateProfile(customerIDStr string, req *types.UpdateCustomerProfileRequest) (*types.CustomerProfileResponse, error) {
	custUUID, err := uuid.Parse(customerIDStr)
	if err != nil {
		return nil, xerr.NewErrMsg("شناسه مشتری نامعتبر است")
	}

	var customer model.Customer
	if err := l.svcCtx.DB.WithContext(l.ctx).First(&customer, "id = ?", custUUID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, xerr.NewErrMsg("حساب کاربری یافت نشد")
		}
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}

	updates := map[string]interface{}{}
	if req.FirstName != "" {
		trimmed := strings.TrimSpace(req.FirstName)
		updates["first_name"] = trimmed
		customer.FirstName = trimmed
	}
	if req.LastName != "" {
		trimmed := strings.TrimSpace(req.LastName)
		updates["last_name"] = trimmed
		customer.LastName = trimmed
	}
	if req.FullName != "" {
		trimmed := strings.TrimSpace(req.FullName)
		updates["full_name"] = trimmed
		customer.FullName = trimmed
	} else if req.FirstName != "" || req.LastName != "" {
		full := strings.TrimSpace(customer.FirstName + " " + customer.LastName)
		updates["full_name"] = full
		customer.FullName = full
	}
	if req.Email != "" {
		trimmed := strings.ToLower(strings.TrimSpace(req.Email))
		if trimmed != strings.ToLower(customer.Email) {
			var emailTaken int64
			if err := l.svcCtx.DB.WithContext(l.ctx).Model(&model.Customer{}).
				Where("LOWER(email) = ? AND id <> ?", trimmed, customer.ID).Count(&emailTaken).Error; err != nil {
				return nil, xerr.NewErrCode(xerr.DatabaseError)
			}
			if emailTaken > 0 {
				return nil, xerr.NewErrMsg("این آدرس ایمیل قبلاً ثبت شده است")
			}
			updates["email"] = trimmed
			updates["email_verified"] = false
			customer.Email = trimmed
			customer.EmailVerified = false
		}
	}
	// Verification flags are server-owned and must never be self-assigned by the profile endpoint.
	if req.Phone != "" {
		cleaned := smsir.NormalizeMobile(req.Phone)
		if cleaned != "" && cleaned != customer.Phone {
			return nil, xerr.NewErrMsg("برای تغییر شماره موبایل باید از طریق کد تایید یکبار مصرف اقدام کنید")
		}
	}
	if req.AvatarURL != "" {
		trimmed := strings.TrimSpace(req.AvatarURL)
		updates["avatar_url"] = trimmed
		customer.AvatarURL = trimmed
	}
	if req.IsCorporate != nil {
		updates["is_corporate"] = *req.IsCorporate
		customer.IsCorporate = *req.IsCorporate
	}
	if req.CompanyName != "" {
		trimmed := strings.TrimSpace(req.CompanyName)
		updates["company_name"] = trimmed
		customer.CompanyName = trimmed
	}
	if req.NationalID != "" {
		trimmed := strings.TrimSpace(req.NationalID)
		updates["national_id"] = trimmed
		customer.NationalID = trimmed
	}
	if req.EconomicCode != "" {
		trimmed := strings.TrimSpace(req.EconomicCode)
		updates["economic_code"] = trimmed
		customer.EconomicCode = trimmed
	}
	if req.RegistrationNo != "" {
		trimmed := strings.TrimSpace(req.RegistrationNo)
		updates["registration_no"] = trimmed
		customer.RegistrationNo = trimmed
	}
	if req.PostalCode != "" {
		trimmed := strings.TrimSpace(req.PostalCode)
		updates["postal_code"] = trimmed
		customer.PostalCode = trimmed
	}
	if req.CompanyAddress != "" {
		trimmed := strings.TrimSpace(req.CompanyAddress)
		updates["company_address"] = trimmed
		customer.CompanyAddress = trimmed
	}
	if req.CompanyPhone != "" {
		trimmed := strings.TrimSpace(req.CompanyPhone)
		updates["company_phone"] = trimmed
		customer.CompanyPhone = trimmed
	}

	if len(updates) > 0 {
		if err := l.svcCtx.DB.WithContext(l.ctx).Model(&customer).Updates(updates).Error; err != nil {
			return nil, xerr.NewErrCode(xerr.DatabaseError)
		}
	}

	resp := mapCustomerResponse(&customer)
	return &resp, nil
}

// LoginWithPassword allows customer login via registered mobile/email and password
func (l *CustomerAuthLogic) LoginWithPassword(req *types.PasswordLoginRequest) (*types.VerifyOTPResponse, error) {
	ident := strings.TrimSpace(req.Identifier)
	pwd := strings.TrimSpace(req.Password)
	if ident == "" || pwd == "" {
		return nil, xerr.NewErrMsg("شماره موبایل/ایمیل و کلمه عبور الزامی است")
	}

	normalizedPhone := smsir.NormalizeMobile(ident)
	cleanEmail := strings.ToLower(ident)

	var customer model.Customer
	err := l.svcCtx.DB.WithContext(l.ctx).
		Where("phone = ? OR LOWER(email) = ?", normalizedPhone, cleanEmail).
		First(&customer).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, xerr.NewErrMsg("کاربری با این مشخصات یافت نشد")
		}
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}

	if !customer.IsActive {
		return nil, xerr.NewErrMsg("حساب کاربری شما مسدود شده است. با پشتیبانی تماس بگیرید")
	}

	if customer.PasswordHash == "" {
		return nil, xerr.NewErrMsg("برای این حساب کلمه عبور ثبت نشده است. لطفاً از طریق ارسال کد یکبار مصرف (OTP) وارد شوید")
	}

	if !customer.CheckPassword(pwd) {
		return nil, xerr.NewErrMsg("کلمه عبور وارد شده نادرست است")
	}

	now := time.Now()
	l.svcCtx.DB.WithContext(l.ctx).Model(&customer).Update("last_login_at", now)

	secret := l.svcCtx.Config.JWT.AccessSecret
	token, err := middleware.GenerateCustomerToken(secret, customer.ID.String(), customer.Phone, 30)
	if err != nil {
		return nil, fmt.Errorf("خطا در ایجاد توکن ورود: %w", err)
	}

	return &types.VerifyOTPResponse{
		Token:    token,
		IsNew:    false,
		Customer: mapCustomerResponse(&customer),
	}, nil
}

// RegisterWithPassword allows direct customer registration via email and password
func (l *CustomerAuthLogic) RegisterWithPassword(req *types.RegisterWithPasswordRequest) (*types.VerifyOTPResponse, error) {
	email := strings.ToLower(strings.TrimSpace(req.Email))
	pwd := strings.TrimSpace(req.Password)
	fullName := strings.TrimSpace(req.FullName)
	phone := strings.TrimSpace(req.Phone)

	if email == "" || !strings.Contains(email, "@") {
		return nil, xerr.NewErrMsg("لطفاً یک آدرس ایمیل معتبر وارد کنید")
	}
	if len(pwd) < 6 {
		return nil, xerr.NewErrMsg("کلمه عبور باید حداقل ۶ کاراکتر باشد")
	}

	// Check if email already registered
	var emailCount int64
	if err := l.svcCtx.DB.WithContext(l.ctx).Model(&model.Customer{}).Where("LOWER(email) = ?", email).Count(&emailCount).Error; err != nil {
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}
	if emailCount > 0 {
		return nil, xerr.NewErrMsg("این آدرس ایمیل قبلاً در سامانه ثبت شده است. لطفاً وارد شوید")
	}

	if phone != "" {
		return nil, xerr.NewErrMsg("برای ثبت شماره همراه، ابتدا وارد حساب شوید و شماره را با کد پیامکی تأیید کنید")
	}
	cleanPhone := fmt.Sprintf("098%s", uuid.New().String()[:8])

	if fullName == "" {
		fullName = strings.Split(email, "@")[0]
	}

	now := time.Now()
	customer := model.Customer{
		Phone:         cleanPhone,
		FullName:      fullName,
		Email:         email,
		EmailVerified: false, // Manual email registrations require OTP verification
		PhoneVerified: false,
		AuthProvider:  "manual",
		BalanceToman:  0,
		IsActive:      true,
		LastLoginAt:   &now,
	}

	if err := customer.SetPassword(pwd); err != nil {
		return nil, fmt.Errorf("خطا در ایجاد کلمه عبور: %w", err)
	}

	if err := l.svcCtx.DB.WithContext(l.ctx).Create(&customer).Error; err != nil {
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}

	secret := l.svcCtx.Config.JWT.AccessSecret
	token, err := middleware.GenerateCustomerToken(secret, customer.ID.String(), customer.Phone, 30)
	if err != nil {
		return nil, fmt.Errorf("خطا در ایجاد توکن ورود: %w", err)
	}

	return &types.VerifyOTPResponse{
		Token:    token,
		IsNew:    true,
		Customer: mapCustomerResponse(&customer),
	}, nil
}

// OAuthSimulate provisions or resumes a social-login customer using ONLY a
// provider-verified account identifier (google_id / github_id). It deliberately
// never logs into an existing account by email: that would let anyone take over
// accounts (including admin-linked customers) by supplying a victim's email.
func (l *CustomerAuthLogic) OAuthSimulate(req *types.OAuthSimulateRequest) (*types.VerifyOTPResponse, error) {
	provider := strings.ToLower(strings.TrimSpace(req.Provider))
	providerID := strings.TrimSpace(req.ID)
	email := strings.ToLower(strings.TrimSpace(req.Email))
	name := strings.TrimSpace(req.Name)
	avatar := strings.TrimSpace(req.Avatar)

	if provider != "google" && provider != "github" {
		return nil, xerr.NewErrMsg("سرویس‌دهنده ورود شبکه اجتماعی نامعتبر است")
	}
	if providerID == "" || email == "" {
		return nil, xerr.NewErrMsg("اطلاعات حساب شبکه اجتماعی ناقص است")
	}

	var customer model.Customer
	var err error
	if provider == "google" {
		err = l.svcCtx.DB.WithContext(l.ctx).Where("google_id = ?", providerID).First(&customer).Error
	} else {
		err = l.svcCtx.DB.WithContext(l.ctx).Where("github_id = ?", providerID).First(&customer).Error
	}

	now := time.Now()
	isNew := false

	if err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, xerr.NewErrCode(xerr.DatabaseError)
		}

		// Never attach a new social identity to an existing account by email.
		var existingEmail int64
		if err := l.svcCtx.DB.WithContext(l.ctx).Model(&model.Customer{}).
			Where("LOWER(email) = ?", email).Count(&existingEmail).Error; err != nil {
			return nil, xerr.NewErrCode(xerr.DatabaseError)
		}
		if existingEmail > 0 {
			return nil, xerr.NewErrMsg("این آدرس ایمیل قبلاً در سامانه ثبت شده است؛ لطفاً با رمز عبور یا کد یکبار مصرف وارد شوید")
		}

		isNew = true
		syntheticPhone := fmt.Sprintf("098%s", uuid.New().String()[:8])
		customer = model.Customer{
			Phone:         syntheticPhone,
			FullName:      name,
			Email:         email,
			EmailVerified: false,
			AuthProvider:  provider,
			AvatarURL:     avatar,
			BalanceToman:  0,
			IsActive:      true,
			LastLoginAt:   &now,
		}
		if provider == "google" {
			customer.GoogleID = providerID
		} else {
			customer.GithubID = providerID
		}
		if err := l.svcCtx.DB.WithContext(l.ctx).Create(&customer).Error; err != nil {
			return nil, xerr.NewErrCode(xerr.DatabaseError)
		}
	} else {
		// Existing social identity: the simulate endpoint has no cryptographic
		// proof of provider ownership, so it must never log into an existing
		// account (provider IDs are public/guessable). Real OAuth verification is
		// required before resuming an existing social account.
		return nil, xerr.NewErrMsg("ورود مجدد با این روش پشتیبانی نمی‌شود؛ لطفاً با رمز عبور یا کد یکبار مصرف وارد شوید")
	}

	secret := l.svcCtx.Config.JWT.AccessSecret
	token, err := middleware.GenerateCustomerToken(secret, customer.ID.String(), customer.Phone, 30)
	if err != nil {
		return nil, fmt.Errorf("خطا در ایجاد توکن ورود: %w", err)
	}

	return &types.VerifyOTPResponse{
		Token:    token,
		IsNew:    isNew,
		Customer: mapCustomerResponse(&customer),
	}, nil
}

// LoginWithGoogleIDToken verifies a Google ID token and logs in / provisions the
// linked social customer.
func (l *CustomerAuthLogic) LoginWithGoogleIDToken(idToken string) (*types.VerifyOTPResponse, error) {
	profile, err := verifyGoogleIDToken(l.ctx, idToken)
	if err != nil {
		return nil, xerr.NewErrMsg(err.Error())
	}
	return l.loginWithOAuthProfile(profile)
}

// LoginWithGitHubCode exchanges a GitHub OAuth code server-side and logs in /
// provisions the linked social customer.
func (l *CustomerAuthLogic) LoginWithGitHubCode(code string) (*types.VerifyOTPResponse, error) {
	profile, err := verifyGitHubCode(l.ctx, code)
	if err != nil {
		return nil, xerr.NewErrMsg(err.Error())
	}
	return l.loginWithOAuthProfile(profile)
}

func (l *CustomerAuthLogic) loginWithOAuthProfile(profile *oauthProfile) (*types.VerifyOTPResponse, error) {
	if profile == nil || profile.ProviderID == "" || profile.Email == "" {
		return nil, xerr.NewErrMsg("اطلاعات حساب شبکه اجتماعی ناقص است")
	}

	var customer model.Customer
	var err error
	if profile.Provider == "google" {
		err = l.svcCtx.DB.WithContext(l.ctx).Where("google_id = ?", profile.ProviderID).First(&customer).Error
	} else {
		err = l.svcCtx.DB.WithContext(l.ctx).Where("github_id = ?", profile.ProviderID).First(&customer).Error
	}

	now := time.Now()
	isNew := false
	if err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, xerr.NewErrCode(xerr.DatabaseError)
		}
		// Do not auto-link by email: require the user to log in with their
		// existing credentials first to prevent unverified-email takeover.
		var existingEmail int64
		if err := l.svcCtx.DB.WithContext(l.ctx).Model(&model.Customer{}).
			Where("LOWER(email) = ?", profile.Email).Count(&existingEmail).Error; err != nil {
			return nil, xerr.NewErrCode(xerr.DatabaseError)
		}
		if existingEmail > 0 {
			return nil, xerr.NewErrMsg("این آدرس ایمیل قبلاً در سامانه ثبت شده است؛ لطفاً با رمز عبور یا کد یکبار مصرف وارد شوید")
		}

		isNew = true
		syntheticPhone := fmt.Sprintf("098%s", uuid.New().String()[:8])
		customer = model.Customer{
			Phone:         syntheticPhone,
			FullName:      profile.Name,
			Email:         profile.Email,
			EmailVerified: profile.EmailVerified,
			AuthProvider:  profile.Provider,
			AvatarURL:     profile.Avatar,
			BalanceToman:  0,
			IsActive:      true,
			LastLoginAt:   &now,
		}
		if profile.Provider == "google" {
			customer.GoogleID = profile.ProviderID
		} else {
			customer.GithubID = profile.ProviderID
		}
		if err := l.svcCtx.DB.WithContext(l.ctx).Create(&customer).Error; err != nil {
			return nil, xerr.NewErrCode(xerr.DatabaseError)
		}
	} else {
		if !customer.IsActive {
			return nil, xerr.NewErrMsg("حساب کاربری شما مسدود شده است")
		}
		updates := map[string]interface{}{"last_login_at": now}
		if customer.AvatarURL == "" && profile.Avatar != "" {
			updates["avatar_url"] = profile.Avatar
			customer.AvatarURL = profile.Avatar
		}
		if customer.FullName == "" && profile.Name != "" {
			updates["full_name"] = profile.Name
			customer.FullName = profile.Name
		}
		if !customer.EmailVerified && profile.EmailVerified {
			updates["email_verified"] = true
			customer.EmailVerified = true
		}
		if err := l.svcCtx.DB.WithContext(l.ctx).Model(&customer).Updates(updates).Error; err != nil {
			return nil, xerr.NewErrCode(xerr.DatabaseError)
		}
	}

	secret := l.svcCtx.Config.JWT.AccessSecret
	token, err := middleware.GenerateCustomerToken(secret, customer.ID.String(), customer.Phone, 30)
	if err != nil {
		return nil, fmt.Errorf("خطا در ایجاد توکن ورود: %w", err)
	}

	return &types.VerifyOTPResponse{
		Token:    token,
		IsNew:    isNew,
		Customer: mapCustomerResponse(&customer),
	}, nil
}

// SetPassword configures or updates the customer's permanent login password
func (l *CustomerAuthLogic) SetPassword(customerIDStr string, req *types.SetPasswordRequest) error {
	custUUID, err := uuid.Parse(customerIDStr)
	if err != nil {
		return xerr.NewErrMsg("شناسه مشتری نامعتبر است")
	}

	var customer model.Customer
	if err := l.svcCtx.DB.WithContext(l.ctx).First(&customer, "id = ?", custUUID).Error; err != nil {
		return xerr.NewErrMsg("حساب کاربری یافت نشد")
	}

	// If a password is already set, the current password is always required.
	if customer.PasswordHash != "" {
		if strings.TrimSpace(req.CurrentPassword) == "" {
			return xerr.NewErrMsg("وارد کردن کلمه عبور فعلی الزامی است")
		}
		if !customer.CheckPassword(req.CurrentPassword) {
			return xerr.NewErrMsg("کلمه عبور فعلی نادرست است")
		}
	}

	if len(req.NewPassword) < 6 {
		return xerr.NewErrMsg("کلمه عبور جدید باید حداقل ۶ کاراکتر باشد")
	}

	if err := customer.SetPassword(req.NewPassword); err != nil {
		return fmt.Errorf("خطا در ذخیره کلمه عبور: %w", err)
	}

	return l.svcCtx.DB.WithContext(l.ctx).Model(&customer).Update("password_hash", customer.PasswordHash).Error
}

func (l *CustomerAuthLogic) consumeOTP(phone, code, customerID string) error {
	code = strings.TrimSpace(code)

	if !mobileRegex.MatchString(phone) || isSyntheticPhone(phone) {
		return xerr.NewErrMsg("شماره موبایل وارد شده معتبر نمی‌باشد")
	}
	if len(code) != 5 {
		return xerr.NewErrMsg("کد تایید باید ۵ رقم باشد")
	}

	// 1. Locate active OTP record
	var otp model.OTPVerification
	err := l.svcCtx.DB.WithContext(l.ctx).
		Where("phone = ? AND customer_id = ? AND used = ?", phone, customerID, false).
		Order("created_at desc").
		First(&otp).Error

	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return xerr.NewErrMsg("کد تاییدی برای این شماره یافت نشد یا منقضی شده است. لطفاً مجدداً درخواست کد دهید")
		}
		return xerr.NewErrCode(xerr.DatabaseError)
	}

	// Check expiration
	if time.Now().After(otp.ExpiresAt) {
		l.svcCtx.DB.WithContext(l.ctx).Model(&otp).Update("used", true)
		return xerr.NewErrMsg("کد تایید منقضی شده است. لطفاً کد جدید دریافت کنید")
	}

	// Check brute force attempts
	if otp.Attempts >= 5 {
		l.svcCtx.DB.WithContext(l.ctx).Model(&otp).Update("used", true)
		return xerr.NewErrMsg("تعداد تلاش‌های ناموفق بیش از حد مجاز است. لطفاً مجدداً درخواست کد ارسال فرمایید")
	}

	// Validate code
	if otp.Code != code {
		l.svcCtx.DB.WithContext(l.ctx).Model(&otp).Where("used = ? AND attempts < ?", false, 5).UpdateColumn("attempts", gorm.Expr("attempts + 1"))
		remainingAttempts := 5 - (otp.Attempts + 1)
		return xerr.NewErrMsg(fmt.Sprintf("کد تایید وارد شده نادرست است (%d فرصت باقی‌مانده)", remainingAttempts))
	}

	update := l.svcCtx.DB.WithContext(l.ctx).Model(&otp).Where("used = ? AND attempts < ? AND expires_at > ?", false, 5, time.Now()).Update("used", true)
	if update.Error != nil {
		return xerr.NewErrCode(xerr.DatabaseError)
	}
	if update.RowsAffected != 1 {
		return xerr.NewErrMsg("کد تأیید معتبر نیست")
	}
	return nil
}

func (l *CustomerAuthLogic) checkProfilePhone(customerID, phone string) error {
	if customerID == "" || !mobileRegex.MatchString(phone) || isSyntheticPhone(phone) {
		return xerr.NewErrMsg("شماره همراه معتبر نیست")
	}
	var count int64
	if err := l.svcCtx.DB.WithContext(l.ctx).Model(&model.Customer{}).Where("phone = ? AND id <> ?", phone, customerID).Count(&count).Error; err != nil {
		return xerr.NewErrCode(xerr.DatabaseError)
	}
	if count > 0 {
		return xerr.NewErrMsg("این شماره همراه متعلق به حساب دیگری است")
	}
	return nil
}

func (l *CustomerAuthLogic) SendProfileOTP(customerID string, req *types.SendOTPRequest) (*types.SendOTPResponse, error) {
	if err := l.checkProfilePhone(customerID, smsir.NormalizeMobile(req.Mobile)); err != nil {
		return nil, err
	}
	return l.sendOTP(req, customerID)
}

func (l *CustomerAuthLogic) VerifyProfileOTP(customerID string, req *types.VerifyOTPRequest) (*types.CustomerProfileResponse, error) {
	phone := smsir.NormalizeMobile(req.Mobile)
	if err := l.checkProfilePhone(customerID, phone); err != nil {
		return nil, err
	}
	if err := l.consumeOTP(phone, req.Code, customerID); err != nil {
		return nil, err
	}
	result := l.svcCtx.DB.WithContext(l.ctx).Model(&model.Customer{}).Where("id = ? AND is_active = ?", customerID, true).Updates(map[string]any{"phone": phone, "phone_verified": true})
	if result.Error != nil || result.RowsAffected != 1 {
		return nil, xerr.NewErrCode(xerr.DatabaseError)
	}
	return l.GetMe(customerID)
}
