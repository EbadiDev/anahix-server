package svc

import (
	"context"
	"log"
	"time"

	"github.com/EbadiDev/anahix-server/internal/config"
	"github.com/EbadiDev/anahix-server/internal/logic/provider/fulfillment"
	"github.com/EbadiDev/anahix-server/internal/logic/provider/payment"
	"github.com/EbadiDev/anahix-server/internal/logic/provider/sms"
	"github.com/EbadiDev/anahix-server/internal/logic/provider/smsir"
	"github.com/EbadiDev/anahix-server/pkg/crypto"
	"github.com/EbadiDev/anahix-server/pkg/secretstore"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

type ServiceContext struct {
	Config              *config.Config
	DB                  *gorm.DB
	Vault               *crypto.Vault
	SMSProvider         *sms.Client
	FulfillmentProvider *fulfillment.Client
	FulfillmentManager  *fulfillment.Manager
	SMSIRClient         *smsir.Client
	PayPingClient       *payment.PayPingClient
	Redis               *redis.Client
}

func NewServiceContext(cfg *config.Config, db *gorm.DB) (*ServiceContext, error) {
	vault, err := crypto.NewVault(cfg.Vault.MasterKey)
	if err != nil {
		return nil, err
	}
	secretstore.SetVault(vault)

	var redisClient *redis.Client
	if cfg.Redis.Addr != "" {
		redisClient = redis.NewClient(&redis.Options{
			Addr:     cfg.Redis.Addr,
			Password: cfg.Redis.Password,
			DB:       cfg.Redis.DB,
		})
		pingCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := redisClient.Ping(pingCtx).Err(); err != nil {
			log.Printf("⚠️ Redis unavailable (%v); falling back to in-memory rate limiting", err)
			_ = redisClient.Close()
			redisClient = nil
		}
	}

	return &ServiceContext{
		Config:              cfg,
		DB:                  db,
		Vault:               vault,
		SMSProvider:         sms.NewClient(),
		FulfillmentProvider: fulfillment.NewClient(""),
		FulfillmentManager:  fulfillment.NewManager(),
		SMSIRClient:         smsir.NewClient(),
		PayPingClient:       payment.NewPayPingClient(),
		Redis:               redisClient,
	}, nil
}
