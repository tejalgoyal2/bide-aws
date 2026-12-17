// Package awsenv builds the clients every Lambda shares.
package awsenv

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/ratelimit"
	"github.com/aws/aws-sdk-go-v2/aws/retry"

	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"

	"github.com/tejalgoyal2/bide-aws/internal/store"
)

// Store opens the table named by TABLE_NAME. DYNAMODB_ENDPOINT points it at
// DynamoDB Local for tests.
func Store(ctx context.Context) (*store.Store, error) {
	table := os.Getenv("TABLE_NAME")
	if table == "" {
		return nil, fmt.Errorf("TABLE_NAME is not set")
	}
	// Reads and writes stay inside the free tier's provisioned capacity, so the
	// nightly read of a whole day is throttled on purpose. Throttles are retried
	// with backoff for as long as it takes, without the SDK's retry quota
	// cutting the run short.
	cfg, err := config.LoadDefaultConfig(ctx, config.WithRetryer(func() aws.Retryer {
		r := retry.NewStandard(func(o *retry.StandardOptions) { o.RateLimiter = ratelimit.None })
		return retry.AddWithMaxBackoffDelay(retry.AddWithMaxAttempts(r, 20), 8*time.Second)
	}))
	if err != nil {
		return nil, err
	}
	db := dynamodb.NewFromConfig(cfg, func(o *dynamodb.Options) {
		if ep := os.Getenv("DYNAMODB_ENDPOINT"); ep != "" {
			o.BaseEndpoint = &ep
		}
	})
	return &store.Store{DB: db, Table: table}, nil
}
