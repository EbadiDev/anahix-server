package result

import (
	"errors"
	"net/http"

	"github.com/EbadiDev/anahix-server/pkg/xerr"
	"github.com/gin-gonic/gin"
)

func HttpResult(ctx *gin.Context, resp interface{}, err error) {
	if err == nil {
		ctx.JSON(http.StatusOK, Success(resp))
		return
	}

	code := xerr.ERROR
	msg := xerr.MapErrMsg(xerr.ERROR)

	var e *xerr.CodeError
	if errors.As(err, &e) {
		code = e.GetErrCode()
		msg = e.GetErrMsg()
	} else {
		msg = err.Error()
	}

	ctx.JSON(httpStatusForCode(code), Error(code, msg))
}

// HttpResultWithErrorData behaves like HttpResult but attaches structured data
// (e.g. lockout status or remaining attempts) to the error envelope.
func HttpResultWithErrorData(ctx *gin.Context, data interface{}, err error) {
	if err == nil {
		ctx.JSON(http.StatusOK, Success(data))
		return
	}

	code := xerr.ERROR
	msg := xerr.MapErrMsg(xerr.ERROR)

	var e *xerr.CodeError
	if errors.As(err, &e) {
		code = e.GetErrCode()
		msg = e.GetErrMsg()
	} else {
		msg = err.Error()
	}

	ctx.JSON(httpStatusForCode(code), ErrorWithData(code, msg, data))
}

func ParamErrorResult(ctx *gin.Context, err error) {
	errMsg := err.Error()
	ctx.JSON(http.StatusBadRequest, Error(xerr.InvalidParams, errMsg))
}

// httpStatusForCode maps application error codes to proper HTTP statuses.
func httpStatusForCode(code uint32) int {
	switch code {
	case xerr.OK:
		return http.StatusOK
	case xerr.InvalidParams:
		return http.StatusBadRequest
	case xerr.Unauthorized:
		return http.StatusUnauthorized
	case xerr.Forbidden:
		return http.StatusForbidden
	case xerr.NotFound, xerr.ProductNotFound, xerr.OrderNotFound:
		return http.StatusNotFound
	case xerr.ProductSlugConflict, xerr.OutOfStock, xerr.ProductInactive, xerr.OrderInvalidStatus, xerr.OrderAlreadyPaid, xerr.OrderExpired, xerr.TwoFactorExpired:
		return http.StatusConflict
	case xerr.InvalidAccessToken, xerr.TwoFactorRequired:
		return http.StatusUnauthorized
	case xerr.PaymentFailed, xerr.PaymentVerification, xerr.InvalidItemPayload:
		return http.StatusBadRequest
	case xerr.GatewayUnavailable:
		return http.StatusServiceUnavailable
	case xerr.VNProviderUnavailable, xerr.VNProviderNotConfigured, xerr.VNProviderBalanceLow, xerr.VNProviderFailed:
		return http.StatusServiceUnavailable
	case xerr.VNInsufficientWallet:
		return http.StatusPaymentRequired
	case xerr.VNOrderNotFound:
		return http.StatusNotFound
	case xerr.VNDisabled, xerr.VNOperatorUnavailable, xerr.VNPriceChanged, xerr.VNOrderInvalidState, xerr.VNWalletDisabled:
		return http.StatusConflict
	case xerr.TooManyRequests:
		return http.StatusTooManyRequests
	case xerr.DatabaseError, xerr.ERROR:
		return http.StatusInternalServerError
	default:
		return http.StatusBadRequest
	}
}
