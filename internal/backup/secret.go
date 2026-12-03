package backup

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
)

// SecretsAPI is the one Secrets Manager call the backup makes.
type SecretsAPI interface {
	GetSecretValue(ctx context.Context, in *secretsmanager.GetSecretValueInput, opts ...func(*secretsmanager.Options)) (*secretsmanager.GetSecretValueOutput, error)
}

// ClientCredentials are the Dev Dashboard app's client ID and secret. The
// secret can mint Admin API tokens at any time: treat it like a permanent
// token (one secret, readable only by the backup's role).
type ClientCredentials struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
}

// ShopifyCredentials reads {"client_id": "...", "client_secret": "..."} from
// Secrets Manager. Errors never include the secret's value.
func ShopifyCredentials(ctx context.Context, sm SecretsAPI, secretID string) (ClientCredentials, error) {
	out, err := sm.GetSecretValue(ctx, &secretsmanager.GetSecretValueInput{SecretId: aws.String(secretID)})
	if err != nil {
		return ClientCredentials{}, fmt.Errorf("reading secret %s: %w", secretID, err)
	}
	if out.SecretString == nil {
		return ClientCredentials{}, fmt.Errorf("secret %s has no string value (was it populated?)", secretID)
	}
	var c ClientCredentials
	if err := json.Unmarshal([]byte(*out.SecretString), &c); err != nil {
		return ClientCredentials{}, fmt.Errorf("secret %s is not valid JSON", secretID)
	}
	if c.ClientID == "" || c.ClientSecret == "" {
		return ClientCredentials{}, fmt.Errorf(`secret %s needs both "client_id" and "client_secret"`, secretID)
	}
	return c, nil
}
