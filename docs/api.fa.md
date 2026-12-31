# نقشهٔ رابط سرور

این جدول 225 مسیر صریح [روتر Gin](../internal/handler/routes.go) را پوشش می‌دهد. ستون سوم فقط میان‌افزار احراز هویت روی گروه یا مسیر را نشان می‌دهد. خط تیره به معنی دسترسی آزاد به داده نیست. برای نمونه مالکیت سفارش و توکن اختیاری در لایهٔ منطق بررسی می‌شوند. مسیرهای شرطی ممکن است در محیط عملیاتی غیرفعال باشند. این فهرست گزارش اجرای درخواست‌ها نیست.

## معماری و نگهداری

- در [راه‌اندازی](../cmd/run.go)، فیلد قدیمی `Postgres` به `orm.InitMySQL` داده می‌شود. در توسعه اگر اتصال برقرار نشود فایل SQLite در مسیر اجرای برنامه ساخته می‌شود. پیش از مهاجرت، درایور واقعی و نسخهٔ پشتیبان را کنترل کنید.
- روتر ← handler برای تبدیل ورودی به DTO ← logic برای بررسی مالکیت، تراکنش و فراخوانی سرویس‌ها ← مدل‌های GORM. وابستگی‌ها در ServiceContext هستند. در پاسخ‌های عادی، علاوه بر HTTP فیلدهای `code`، `msg` و `data` را بررسی کنید.
- برای ورود یا ایجاد حساب، `POST /api/v1/auth/otp/send` با mobile و سپس `otp/verify` با mobile و code استفاده می‌شود. اتصال شماره به حساب جاری از دو مسیر جداگانهٔ `me/phone` با Bearer استفاده می‌کند. کد این دو جریان قابل جابه‌جایی نیست.
- پیامک از تنظیمات گروه sms در جدول system می‌آید. فعال‌سازی، کلید و شناسهٔ الگوی تأییدشده را در پنل وارد کنید. نام پارامتر الگو `CODE` است. [راهنمای REST](https://sms.ir/rest-api/) و [وب‌سرویس](https://sms.ir/web-service/). درخواست سرور به `POST /v1/send/verify` با هدر `x-api-key` و بدنهٔ mobile، templateId و parameters ارسال می‌شود. پذیرش درخواست و دریافت messageId تضمین تحویل به گوشی نیست. در نصب‌های قدیمی شناسهٔ نمونهٔ 100000 را بازبینی کنید.
- برای تغییر قرارداد، [انواع](../internal/types/types.go)، روتر، کلاینت و آزمون‌ها را با هم مرور کنید. با `go test ./...` آزمون‌ها را اجرا کنید.

| روش | مسیر | احراز هویت |
|---|---|---|
| `GET` | `/healthz` | — |
| `GET` | `/readyz` | — |
| `GET` | `/uploads/media/*filepath` | — |
| `GET` | `/uploads/tickets/*filepath` | — |
| `GET` | `/api/v1/init/status` | — |
| `POST` | `/api/v1/init` | — |
| `POST` | `/api/v1/auth/otp/send` | — |
| `POST` | `/api/v1/auth/otp/verify` | — |
| `POST` | `/api/v1/auth/password/login` | — |
| `POST` | `/api/v1/auth/register` | — |
| `POST` | `/api/v1/auth/social/simulate` | — |
| `POST` | `/api/v1/auth/social/google` | — |
| `POST` | `/api/v1/auth/social/github` | — |
| `POST` | `/api/v1/auth/password/set` | مشتری |
| `GET` | `/api/v1/auth/me` | مشتری |
| `POST` | `/api/v1/auth/me/phone/send` | مشتری |
| `POST` | `/api/v1/auth/me/phone/verify` | مشتری |
| `PUT` | `/api/v1/auth/me` | مشتری |
| `GET` | `/api/v1/auth/my-reviews` | مشتری |
| `GET` | `/api/v1/banners` | — |
| `GET` | `/api/v1/system/theme` | — |
| `GET` | `/api/v1/products` | — |
| `GET` | `/api/v1/products/:slug` | — |
| `GET` | `/api/v1/products/:slug/reviews` | — |
| `GET` | `/api/v1/products/:slug/review-eligibility` | — |
| `GET` | `/api/v1/store/categories` | — |
| `POST` | `/api/v1/reviews` | — |
| `POST` | `/api/v1/reviews/:id/helpful` | — |
| `POST` | `/api/v1/orders` | — |
| `POST` | `/api/v1/orders/check-stock` | — |
| `GET` | `/api/v1/orders/:order_id` | — |
| `POST` | `/api/v1/orders/:order_id/2fa` | — |
| `GET` | `/api/v1/orders/:order_id/invoice` | — |
| `PUT` | `/api/v1/orders/:order_id/invoice-buyer` | — |
| `GET` | `/api/v1/payments` | — |
| `GET` | `/api/v1/payments/verify/payping` | — |
| `POST` | `/api/v1/payments/verify/payping` | — |
| `GET` | `/payment/callback/payping` | — |
| `POST` | `/payment/callback/payping` | — |
| `GET` | `/api/v1/announcements` | — |
| `POST` | `/api/v1/stock-alerts` | — |
| `GET` | `/api/v1/coupons` | — |
| `POST` | `/api/v1/coupons/validate` | — |
| `GET` | `/api/v1/loyalty/profile` | — |
| `GET` | `/api/v1/loyalty/tiers` | — |
| `GET` | `/api/v1/referrals/stats` | مشتری |
| `POST` | `/api/v1/referrals/transfer-to-wallet` | مشتری |
| `GET` | `/api/v1/wallet/ledger` | مشتری |
| `POST` | `/api/v1/tickets` | مشتری |
| `GET` | `/api/v1/tickets` | مشتری |
| `GET` | `/api/v1/tickets/:id` | مشتری |
| `POST` | `/api/v1/tickets/:id/reply` | مشتری |
| `POST` | `/api/v1/tickets/:id/close` | مشتری |
| `POST` | `/api/v1/tickets/:id/rate` | مشتری |
| `PATCH` | `/api/v1/tickets/:id/notifications` | مشتری |
| `PUT` | `/api/v1/tickets/:id/notifications` | مشتری |
| `POST` | `/api/v1/tickets/upload` | مشتری |
| `GET` | `/api/v1/notifications` | مشتری |
| `POST` | `/api/v1/notifications/:id/read` | مشتری |
| `POST` | `/api/v1/notifications/read-all` | مشتری |
| `POST` | `/api/v1/favorites/toggle` | مشتری |
| `GET` | `/api/v1/favorites` | مشتری |
| `GET` | `/api/v1/content/categories` | — |
| `GET` | `/api/v1/content/templates` | — |
| `GET` | `/api/v1/content/services` | — |
| `GET` | `/api/v1/articles` | — |
| `GET` | `/api/v1/articles/:slug` | — |
| `POST` | `/api/v1/articles/:slug/like` | — |
| `POST` | `/api/v1/articles/:slug/comments` | — |
| `GET` | `/api/v1/help/guides` | — |
| `GET` | `/api/v1/help/guides/:slug` | — |
| `POST` | `/api/v1/help/guides/:slug/vote` | — |
| `GET` | `/api/v1/virtual-numbers/services` | — |
| `GET` | `/api/v1/virtual-numbers/countries` | — |
| `GET` | `/api/v1/virtual-numbers/catalog` | — |
| `POST` | `/api/v1/virtual-numbers/orders` | مشتری |
| `GET` | `/api/v1/virtual-numbers/orders/:order_id` | مشتری |
| `POST` | `/api/v1/virtual-numbers/orders/:order_id/cancel` | مشتری |
| `POST` | `/api/v1/virtual-numbers/orders/:order_id/finish` | مشتری |
| `GET` | `/api/v1/admin/products` | مدیر |
| `GET` | `/api/v1/admin/products/:id` | مدیر |
| `POST` | `/api/v1/admin/products` | مدیر |
| `PUT` | `/api/v1/admin/products/:id` | مدیر |
| `DELETE` | `/api/v1/admin/products/:id` | مدیر |
| `POST` | `/api/v1/admin/inventory/bulk-import` | مدیر |
| `GET` | `/api/v1/admin/inventory` | مدیر |
| `GET` | `/api/v1/admin/inventory/stats` | مدیر |
| `POST` | `/api/v1/admin/inventory/replace-key` | مدیر |
| `GET` | `/api/v1/admin/inventory/export` | مدیر |
| `GET` | `/api/v1/admin/coupons` | مدیر |
| `POST` | `/api/v1/admin/coupons` | مدیر |
| `PUT` | `/api/v1/admin/coupons/:id` | مدیر |
| `PUT` | `/api/v1/admin/coupons/:id/toggle` | مدیر |
| `DELETE` | `/api/v1/admin/coupons/:id` | مدیر |
| `GET` | `/api/v1/admin/reviews` | مدیر |
| `PUT` | `/api/v1/admin/reviews/:id/status` | مدیر |
| `POST` | `/api/v1/admin/reviews/:id/reply` | مدیر |
| `PUT` | `/api/v1/admin/reviews/:id/feature` | مدیر |
| `DELETE` | `/api/v1/admin/reviews/:id` | مدیر |
| `GET` | `/api/v1/admin/tickets` | مدیر |
| `GET` | `/api/v1/admin/tickets/:id` | مدیر |
| `POST` | `/api/v1/admin/tickets/:id/reply` | مدیر |
| `PUT` | `/api/v1/admin/tickets/:id` | مدیر |
| `DELETE` | `/api/v1/admin/tickets/:id` | مدیر |
| `POST` | `/api/v1/admin/tickets/upload` | مدیر |
| `GET` | `/api/v1/admin/customers` | مدیر |
| `GET` | `/api/v1/admin/customers/:id` | مدیر |
| `POST` | `/api/v1/admin/customers/:id/wallet-adjust` | مدیر + نقش |
| `PUT` | `/api/v1/admin/customers/:id` | مدیر + نقش |
| `POST` | `/api/v1/admin/customers/:id/sms` | مدیر |
| `POST` | `/api/v1/admin/customers/:id/replace-key` | مدیر + نقش |
| `GET` | `/api/v1/admin/orders` | مدیر |
| `GET` | `/api/v1/admin/orders/all` | مدیر |
| `PUT` | `/api/v1/admin/orders/:order_id/status` | مدیر |
| `GET` | `/api/v1/admin/orders/:order_id` | مدیر |
| `POST` | `/api/v1/admin/orders/:order_id/2fa-request` | مدیر |
| `POST` | `/api/v1/admin/orders/:order_id/complete` | مدیر |
| `POST` | `/api/v1/admin/orders/:order_id/retry-bot` | مدیر |
| `GET` | `/api/v1/admin/orders/:order_id/invoice` | مدیر |
| `GET` | `/api/v1/admin/announcements` | مدیر |
| `POST` | `/api/v1/admin/announcements` | مدیر |
| `PUT` | `/api/v1/admin/announcements/:id` | مدیر |
| `DELETE` | `/api/v1/admin/announcements/:id` | مدیر |
| `GET` | `/api/v1/admin/customer-notifications` | مدیر |
| `POST` | `/api/v1/admin/customer-notifications` | مدیر |
| `DELETE` | `/api/v1/admin/customer-notifications/:id` | مدیر |
| `GET` | `/api/v1/admin/notifications/stats` | مدیر |
| `GET` | `/api/v1/admin/settings/billing` | مدیر |
| `POST` | `/api/v1/admin/settings/billing` | مدیر + نقش |
| `GET` | `/api/v1/admin/payments` | مدیر |
| `POST` | `/api/v1/admin/payments/payping/lookup` | مدیر + نقش |
| `PUT` | `/api/v1/admin/payments/:id` | مدیر + نقش |
| `GET` | `/api/v1/admin/settings/sms` | مدیر |
| `POST` | `/api/v1/admin/settings/sms` | مدیر + نقش |
| `POST` | `/api/v1/admin/settings/sms/test` | مدیر + نقش |
| `GET` | `/api/v1/admin/settings/virtual-numbers` | مدیر |
| `POST` | `/api/v1/admin/settings/virtual-numbers` | مدیر + نقش |
| `GET` | `/api/v1/admin/virtual-numbers/orders` | مدیر |
| `GET` | `/api/v1/admin/settings/instant-delivery` | مدیر |
| `POST` | `/api/v1/admin/settings/instant-delivery` | مدیر + نقش |
| `GET` | `/api/v1/admin/delivery/provider-catalog` | مدیر |
| `GET` | `/api/v1/admin/delivery/groups` | مدیر |
| `POST` | `/api/v1/admin/delivery/groups/strategy` | مدیر |
| `DELETE` | `/api/v1/admin/delivery/groups/:group_tag` | مدیر |
| `POST` | `/api/v1/admin/delivery/products/link` | مدیر |
| `GET` | `/api/v1/admin/providers/settings` | مدیر |
| `POST` | `/api/v1/admin/providers/settings` | مدیر + نقش |
| `POST` | `/api/v1/admin/providers/test` | مدیر |
| `GET` | `/api/v1/admin/providers/catalog` | مدیر |
| `GET` | `/api/v1/admin/providers/products` | مدیر |
| `POST` | `/api/v1/admin/providers/products/bulk-import` | مدیر + نقش |
| `GET` | `/api/v1/admin/providers/alerts` | مدیر |
| `POST` | `/api/v1/admin/providers/alerts/:id/resolve` | مدیر + نقش |
| `POST` | `/api/v1/admin/providers/sync-all` | مدیر + نقش |
| `GET` | `/api/v1/admin/providers/:key/topups` | مدیر |
| `POST` | `/api/v1/admin/providers/:key/topups` | مدیر + نقش |
| `GET` | `/api/v1/admin/products/:id/supplier-bindings` | مدیر |
| `POST` | `/api/v1/admin/products/:id/supplier-bindings` | مدیر + نقش |
| `DELETE` | `/api/v1/admin/supplier-bindings/:id` | مدیر + نقش |
| `GET` | `/api/v1/admin/reports/profit` | مدیر |
| `GET` | `/api/v1/admin/providers/aisubs/tools/proxies` | مدیر |
| `POST` | `/api/v1/admin/providers/aisubs/tools/autoreg` | مدیر + نقش |
| `GET` | `/api/v1/admin/providers/aisubs/tools/autoreg/:batch` | مدیر |
| `POST` | `/api/v1/admin/providers/aisubs/tools/codex` | مدیر + نقش |
| `GET` | `/api/v1/admin/providers/aisubs/tools/codex/:batch` | مدیر |
| `POST` | `/api/v1/admin/providers/aisubs/tools/mailbox-otp` | مدیر + نقش |
| `GET` | `/api/v1/admin/pricing-rules` | مدیر |
| `POST` | `/api/v1/admin/pricing-rules` | مدیر + نقش |
| `PUT` | `/api/v1/admin/pricing-rules/:id` | مدیر + نقش |
| `DELETE` | `/api/v1/admin/pricing-rules/:id` | مدیر + نقش |
| `POST` | `/api/v1/admin/providers/import` | مدیر |
| `POST` | `/api/v1/admin/providers/sync-inventory` | مدیر |
| `POST` | `/api/v1/admin/delivery/sync-inventory` | مدیر |
| `GET` | `/api/v1/admin/store/categories` | مدیر |
| `POST` | `/api/v1/admin/store/categories` | مدیر |
| `PUT` | `/api/v1/admin/store/categories/:id` | مدیر |
| `DELETE` | `/api/v1/admin/store/categories/:id` | مدیر |
| `GET` | `/api/v1/admin/logs/transactions` | مدیر |
| `PUT` | `/api/v1/admin/logs/transactions/:id/status` | مدیر + نقش |
| `GET` | `/api/v1/admin/logs/actions` | مدیر |
| `GET` | `/api/v1/admin/articles` | مدیر |
| `GET` | `/api/v1/admin/articles/:id` | مدیر |
| `POST` | `/api/v1/admin/articles` | مدیر |
| `PUT` | `/api/v1/admin/articles/:id` | مدیر |
| `DELETE` | `/api/v1/admin/articles/:id` | مدیر |
| `GET` | `/api/v1/admin/help/guides` | مدیر |
| `GET` | `/api/v1/admin/help/guides/:id` | مدیر |
| `POST` | `/api/v1/admin/help/guides` | مدیر |
| `PUT` | `/api/v1/admin/help/guides/:id` | مدیر |
| `DELETE` | `/api/v1/admin/help/guides/:id` | مدیر |
| `GET` | `/api/v1/admin/content/categories` | مدیر |
| `POST` | `/api/v1/admin/content/categories` | مدیر |
| `PUT` | `/api/v1/admin/content/categories/:id` | مدیر |
| `DELETE` | `/api/v1/admin/content/categories/:id` | مدیر |
| `GET` | `/api/v1/admin/content/comments` | مدیر |
| `PUT` | `/api/v1/admin/content/comments/:id` | مدیر |
| `DELETE` | `/api/v1/admin/content/comments/:id` | مدیر |
| `GET` | `/api/v1/admin/content/templates` | مدیر |
| `POST` | `/api/v1/admin/content/templates` | مدیر |
| `PUT` | `/api/v1/admin/content/templates/:id` | مدیر |
| `DELETE` | `/api/v1/admin/content/templates/:id` | مدیر |
| `GET` | `/api/v1/admin/content/services` | مدیر |
| `POST` | `/api/v1/admin/content/services` | مدیر |
| `PUT` | `/api/v1/admin/content/services/:id` | مدیر |
| `DELETE` | `/api/v1/admin/content/services/:id` | مدیر |
| `GET` | `/api/v1/admin/bi/overview` | مدیر |
| `GET` | `/api/v1/admin/loyalty/tiers` | مدیر |
| `POST` | `/api/v1/admin/loyalty/tiers` | مدیر |
| `PUT` | `/api/v1/admin/loyalty/tiers/:id` | مدیر |
| `DELETE` | `/api/v1/admin/loyalty/tiers/:id` | مدیر |
| `GET` | `/api/v1/admin/loyalty/settings` | مدیر |
| `POST` | `/api/v1/admin/loyalty/settings` | مدیر |
| `GET` | `/api/v1/admin/banners` | مدیر |
| `POST` | `/api/v1/admin/banners` | مدیر |
| `PUT` | `/api/v1/admin/banners/:id` | مدیر |
| `DELETE` | `/api/v1/admin/banners/:id` | مدیر |
| `GET` | `/api/v1/admin/settings/theme` | مدیر |
| `POST` | `/api/v1/admin/settings/theme` | مدیر |
| `POST` | `/api/v1/admin/upload/media` | مدیر |
| `GET` | `/api/v1/admin/settings/5sim` | مدیر |
| `POST` | `/api/v1/admin/settings/5sim` | مدیر |
| `GET` | `/api/v1/admin/settings/insightx` | مدیر |
| `POST` | `/api/v1/admin/settings/insightx` | مدیر |
| `GET` | `/api/v1/admin/insightx/products` | مدیر |
| `GET` | `/health` | — |


## سرویس، کشور و اپراتور شماره مجازی

- `GET /api/v1/admin/virtual-numbers/services` فهرست کامل سرویس‌ها و تنظیمات ذخیره‌شده را می‌دهد. برای انتخاب کشور، `GET /api/v1/admin/virtual-numbers/countries?service=telegram` را با نام همان سرویس فراخوانی کنید. این مسیر مدیریتی حتی پیشنهادهای پنهان در ویترین را نمایش می‌دهد.
- فقط مدیر کل می‌تواند `POST /api/v1/admin/virtual-numbers/services` را برای جایگزینی تنظیمات ارسال کند. نمونهٔ زیر تلگرام را فقط برای دو اپراتور انگلستان و همهٔ اپراتورهای فرانسه نمایش می‌دهد و برای استیم محدودیت کشور نمی‌گذارد. شناسه‌های سرویس، کشور و اپراتور از خروجی زنده انتخاب می‌شوند.

```json
{"show_all":false,"selected":["telegram","steam"],"rules":{"telegram":{"england":["virtual34","virtual51"],"france":[]}}}
```

- نبود کلید یک سرویس در `rules` یعنی همهٔ کشورها مجازند. نگاشت خالی برای آن سرویس یعنی همهٔ کشورها پنهان‌اند. آرایهٔ خالی برای یک کشور یعنی همهٔ اپراتورهایش مجازند. فهرست اپراتورهای مشخص، مقدار عمومی `any` را قبول نمی‌کند. ارسال `rules: {}` همهٔ محدودیت‌های کشور و اپراتور را پاک می‌کند. حذف فیلد از درخواست قدیمی، محدودیت‌های قبلی را حفظ می‌کند.
- سیاست در جدول `system` با کلید `vn_service_selection` و یک ردیف `vn_rule_<service>` برای هر سرویس محدود در گروه `vn_country_rules`، در یک تراکنش ذخیره می‌شود. خرید و فهرست عمومی از همین سیاست استفاده می‌کنند و پیگیری سفارش قبلی مستقل است.
- در فهرست عمومی، برای سرویس محدود بدون قیمت تازه، `total_qty = -1` و قیمت صفر نشان‌دهندهٔ نیاز به استعلام کشورهاست. پس از استعلام، جمع موجودی و حداقل قیمت فقط از پیشنهادهای مجاز و موجود در حافظهٔ دو دقیقه‌ای محاسبه می‌شوند.
