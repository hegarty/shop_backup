package backup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
)

// SecretsAPI is the one Secrets Manager call the backup makes.
type SecretsAPI interface {
	GetSecretValue(ctx context.Context, in *secretsmanager.GetSecretValueInput, opts ...func(*secretsmanager.Options)) (*secretsmanager.GetSecretValueOutput, error)
}

// ShopifyToken reads the Admin API token from a secret whose value is JSON
// {"admin_api_token": "..."}. Errors never include the secret's value.
func ShopifyToken(ctx context.Context, sm SecretsAPI, secretID string) (string, error) {
	out, err := sm.GetSecretValue(ctx, &secretsmanager.GetSecretValueInput{SecretId: aws.String(secretID)})
	if err != nil {
		return "", fmt.Errorf("reading secret %s: %w", secretID, err)
	}
	if out.SecretString == nil {
		return "", fmt.Errorf("secret %s has no string value (was it populated?)", secretID)
	}
	var v struct {
		AdminAPIToken string `json:"admin_api_token"`
	}
	if err := json.Unmarshal([]byte(*out.SecretString), &v); err != nil {
		return "", fmt.Errorf("secret %s is not valid JSON", secretID)
	}
	if v.AdminAPIToken == "" {
		return "", errors.New("secret " + secretID + ` has no "admin_api_token" field`)
	}
	return v.AdminAPIToken, nil
}
