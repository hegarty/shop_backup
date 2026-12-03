// Command backup takes the daily Shopify product and inventory backup for one
// store and writes it to S3 (layout: internal/snapshot). It runs as a Lambda
// function invoked by EventBridge Scheduler — outside EKS and outside any
// VPC, so backups continue while the cluster is torn down.
//
// Configuration (environment):
//
//	BACKUP_TENANT             tenant ID and S3 key prefix, e.g. "devmoto"
//	SHOPIFY_SHOP              e.g. "devmoto.myshopify.com"
//	SHOPIFY_CREDENTIALS_SECRET_ID  Secrets Manager ID holding the Dev Dashboard
//	                          app's {"client_id": "...", "client_secret": "..."}
//	BACKUP_BUCKET             destination bucket (Lambda mode)
//
// Outside Lambda it runs once and writes to a local directory instead of S3,
// for verification runs from a workstation:
//
//	backup -out ./snapshot-check
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"

	"github.com/hegarty/shop_backup/internal/backup"
	"github.com/hegarty/shop_backup/internal/shopify"
)

type settings struct {
	tenant, shop, secretID, bucket string
}

func loadSettings(needBucket bool) (settings, error) {
	s := settings{
		tenant:   os.Getenv("BACKUP_TENANT"),
		shop:     os.Getenv("SHOPIFY_SHOP"),
		secretID: os.Getenv("SHOPIFY_CREDENTIALS_SECRET_ID"),
		bucket:   os.Getenv("BACKUP_BUCKET"),
	}
	var missing []string
	for name, v := range map[string]string{"BACKUP_TENANT": s.tenant, "SHOPIFY_SHOP": s.shop, "SHOPIFY_CREDENTIALS_SECRET_ID": s.secretID} {
		if v == "" {
			missing = append(missing, name)
		}
	}
	if needBucket && s.bucket == "" {
		missing = append(missing, "BACKUP_BUCKET")
	}
	if len(missing) > 0 {
		return s, fmt.Errorf("missing environment: %v", missing)
	}
	return s, nil
}

// Result is the Lambda's return value (visible in the invocation record).
type Result struct {
	Tenant      string `json:"tenant"`
	Snapshot    string `json:"snapshot"`
	Products    int64  `json:"products"`
	ProductRows int64  `json:"product_csv_rows"`
	Inventory   int64  `json:"inventory_rows"`
}

func run(ctx context.Context, s settings, store backup.Store) (Result, error) {
	awsCfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return Result{}, fmt.Errorf("loading AWS config: %w", err)
	}
	creds, err := backup.ShopifyCredentials(ctx, secretsmanager.NewFromConfig(awsCfg), s.secretID)
	if err != nil {
		return Result{}, err
	}
	// Client credentials grant: a fresh 24-hour token every run.
	token, err := shopify.ExchangeClientCredentials(ctx, s.shop, creds.ClientID, creds.ClientSecret, nil)
	if err != nil {
		return Result{}, err
	}
	client, err := shopify.New(s.shop, token, nil)
	if err != nil {
		return Result{}, err
	}
	if store == nil {
		store = backup.S3Store{Client: s3.NewFromConfig(awsCfg), Bucket: s.bucket}
	}

	start := time.Now()
	m, err := backup.Run(ctx, backup.Config{Tenant: s.tenant, Shop: s.shop}, client, store)
	if err != nil {
		return Result{}, err
	}
	res := Result{Tenant: m.Tenant, Snapshot: m.StartedAt.Format(time.DateOnly)}
	for _, f := range m.Files {
		switch f.Name {
		case "products.jsonl":
			res.Products = f.Records
		case "products.csv":
			res.ProductRows = f.Records
		case "inventory.csv":
			res.Inventory = f.Records
		}
	}
	slog.InfoContext(ctx, "snapshot complete", "tenant", res.Tenant, "snapshot", res.Snapshot,
		"products", res.Products, "product_csv_rows", res.ProductRows, "inventory_rows", res.Inventory,
		"duration_ms", time.Since(start).Milliseconds())
	return res, nil
}

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))

	if os.Getenv("AWS_LAMBDA_FUNCTION_NAME") != "" {
		s, err := loadSettings(true)
		if err != nil {
			slog.Error("configuration", "error", err)
			os.Exit(1)
		}
		// The scheduler's payload carries nothing the backup needs.
		lambda.Start(func(ctx context.Context) (Result, error) {
			res, err := run(ctx, s, nil)
			if err != nil {
				slog.ErrorContext(ctx, "snapshot failed", "tenant", s.tenant, "error", err)
			}
			return res, err
		})
		return
	}

	out := flag.String("out", "", "write the snapshot under this local directory instead of S3")
	flag.Parse()
	if *out == "" {
		fmt.Fprintln(os.Stderr, "outside Lambda, -out DIR is required (local verification run)")
		os.Exit(2)
	}
	s, err := loadSettings(false)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 14*time.Minute)
	defer cancel()
	if _, err := run(ctx, s, backup.DirStore{Root: *out}); err != nil {
		if errors.Is(err, backup.ErrEmptyCatalog) {
			fmt.Fprintln(os.Stderr, "check SHOPIFY_SHOP and the token: the store returned no products")
		}
		slog.Error("snapshot failed", "error", err)
		os.Exit(1)
	}
}
