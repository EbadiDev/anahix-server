package xerr

var message = map[uint32]string{
	OK:                  "عملیات با موفقیت انجام شد",
	ERROR:               "خطای داخلی سرور رخ داده است",
	InvalidParams:       "پارامترهای ارسالی نامعتبر است",
	Unauthorized:        "احراز هویت انجام نشده است",
	Forbidden:           "عدم دسترسی به منبع درخواستی",
	NotFound:            "موردی یافت نشد",
	DatabaseError:       "خطای پایگاه داده",
	TooManyRequests:     "تعداد درخواست‌ها بیش از حد مجاز است", 
	ProductNotFound:     "محصول مورد نظر یافت نشد",
	ProductInactive:     "محصول در حال حاضر غیرفعال است",
	OutOfStock:          "موجودی این محصول به اتمام رسیده است",
	ProductSlugConflict: "این اسلاگ قبلاً ثبت شده است. محصول موجود را ویرایش کنید یا اسلاگ دیگری بنویسید.",
	InvalidItemPayload:  "اطلاعات آیتم دیجیتال نامعتبر است",
	OrderNotFound:       "سفارش مورد نظر یافت نشد",
	OrderExpired:        "مهلت پرداخت سفارش منقضی شده است",
	OrderAlreadyPaid:    "سفارش قبلاً پرداخت شده است",
	OrderInvalidStatus:  "وضعیت سفارش برای این عملیات مجاز نیست",
	InvalidAccessToken:  "توکن دسترسی سفارش نامعتبر است",
	TwoFactorRequired:   "نیاز به ارسال کد تایید دومرحله‌ای است",
	TwoFactorExpired:    "مهلت ارسال کد تایید دومرحله‌ای منقضی شده است",
	PaymentFailed:       "پرداخت ناموفق بود",
	PaymentVerification: "خطا در تایید تراکنش بانکی",
	GatewayUnavailable:  "درگاه پرداخت در دسترس نیست",

	VNDisabled:              "فروش شماره مجازی موقتاً توسط مدیریت غیرفعال شده است",
	VNProviderUnavailable:   "سامانه شماره مجازی در دسترس نیست؛ دوباره تلاش کنید",
	VNInvalidSelection:      "انتخاب شماره مجازی نامعتبر است",
	VNOperatorUnavailable:   "موجودی این اپراتور تأیید نشد؛ کشور یا اپراتور دیگری را انتخاب کنید",
	VNPriceChanged:          "قیمت شماره تغییر کرده است؛ دوباره انتخاب کنید",
	VNInsufficientWallet:    "موجودی کیف پول کافی نیست",
	VNProviderNotConfigured: "سامانه شماره مجازی پیکربندی نشده است؛ با پشتیبانی تماس بگیرید",
	VNProviderBalanceLow:    "موجودی حساب تأمین‌کننده کافی نیست؛ با پشتیبانی تماس بگیرید",
	VNOrderNotFound:         "سفارش شماره مجازی یافت نشد",
	VNOrderInvalidState:     "وضعیت سفارش اجازه این عملیات را نمی‌دهد",
	VNWalletDisabled:        "پرداخت از کیف پول فعال نیست",
	VNProviderFailed:        "خطا در ارتباط با سامانه شماره مجازی؛ دوباره تلاش کنید",
}

func MapErrMsg(errCode uint32) string {
	if msg, ok := message[errCode]; ok {
		return msg
	}
	return "خطای ناشناخته رخ داده است"
}
