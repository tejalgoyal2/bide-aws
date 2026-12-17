//go:build integration

package store_test

// Integration tests against DynamoDB Local in Docker (Testcontainers), with
// the same table shape Terraform creates. Run: go test -tags integration ./...

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/tejalgoyal2/bide-aws/internal/store"
	"github.com/tejalgoyal2/bide-aws/internal/svcday"
)

func dynamoLocal(t *testing.T) *dynamodb.Client {
	t.Helper()
	ctx := context.Background()
	c, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        "amazon/dynamodb-local:2.6.1",
			Cmd:          []string{"-jar", "DynamoDBLocal.jar", "-inMemory"},
			ExposedPorts: []string{"8000/tcp"},
			WaitingFor:   wait.ForListeningPort("8000/tcp"),
		},
		Started: true,
	})
	if err != nil {
		t.Skipf("no Docker for DynamoDB Local: %v", err)
	}
	t.Cleanup(func() { _ = c.Terminate(ctx) })
	ep, err := c.PortEndpoint(ctx, "8000/tcp", "http")
	if err != nil {
		t.Fatal(err)
	}
	db := dynamodb.New(dynamodb.Options{
		Region:       "ca-central-1",
		BaseEndpoint: aws.String(ep),
		Credentials:  credentials.NewStaticCredentialsProvider("local", "local", ""),
	})
	// Same keys as infra/modules/stack/dynamodb.tf.
	_, err = db.CreateTable(ctx, &dynamodb.CreateTableInput{
		TableName: aws.String("bide-test"),
		AttributeDefinitions: []types.AttributeDefinition{
			{AttributeName: aws.String("pk"), AttributeType: types.ScalarAttributeTypeS},
			{AttributeName: aws.String("sk"), AttributeType: types.ScalarAttributeTypeN},
		},
		KeySchema: []types.KeySchemaElement{
			{AttributeName: aws.String("pk"), KeyType: types.KeyTypeHash},
			{AttributeName: aws.String("sk"), KeyType: types.KeyTypeRange},
		},
		BillingMode: types.BillingModePayPerRequest,
	})
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func TestSnapshotsReadBackInOrderAcrossPartitions(t *testing.T) {
	ctx := context.Background()
	st := &store.Store{DB: dynamoLocal(t), Table: "bide-test"}
	// 2026-03-07 holds the spring-forward: its 24-hour window runs past the next date's
	// 3 am, so the read must reach into the next partition.
	date := "2026-03-07"
	from, to := svcday.Window(date)
	var want []int64
	for ts := from - 120; ts < to+120; ts += 997 {
		if err := st.PutSnapshot(ctx, store.Vehicles, ts, []byte(fmt.Sprint(ts))); err != nil {
			t.Fatal(err)
		}
		if ts >= from && ts < to {
			want = append(want, ts)
		}
	}
	// A repeated write of the same feed timestamp is an overwrite, not a copy.
	if err := st.PutSnapshot(ctx, store.Vehicles, want[3], []byte("again")); err != nil {
		t.Fatal(err)
	}
	got, err := st.Snapshots(ctx, store.Vehicles, date, from, to)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want) {
		t.Fatalf("read %d snapshots, want %d", len(got), len(want))
	}
	for i := range got {
		if got[i].TS != want[i] {
			t.Fatalf("snapshot %d: ts %d, want %d", i, got[i].TS, want[i])
		}
	}
	if string(got[3].Z) != "again" {
		t.Fatal("overwrite lost")
	}
	if len(want) < 80 || svcday.Of(want[len(want)-1]) == date {
		t.Fatal("test data never reached the next date's partition")
	}
}

func TestLatestLooksBackAcrossThreeAM(t *testing.T) {
	ctx := context.Background()
	st := &store.Store{DB: dynamoLocal(t), Table: "bide-test"}
	from, _ := svcday.Window("2026-12-17")
	if err := st.PutSnapshot(ctx, store.Trips, from-30, []byte("last of the 16th")); err != nil {
		t.Fatal(err)
	}
	s, err := st.Latest(ctx, store.Trips, time.Unix(from+60, 0))
	if err != nil || s == nil || s.TS != from-30 {
		t.Fatalf("latest: %+v %v", s, err)
	}
}

func TestDaysNewestFirstAndBefore(t *testing.T) {
	ctx := context.Background()
	st := &store.Store{DB: dynamoLocal(t), Table: "bide-test"}
	for _, d := range []string{"2026-12-14", "2026-12-15", "2026-12-16"} {
		if err := st.PutDay(ctx, d, map[string]any{"events": 1, "params": map[string]any{"fitted": map[string]any{"rho": 0.9}}}); err != nil {
			t.Fatal(err)
		}
	}
	days, err := st.Days(ctx, "2026-12-16", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(days) != 2 || days[0]["date"] != "2026-12-15" || days[1]["date"] != "2026-12-14" {
		t.Fatalf("days: %v", days)
	}
}
