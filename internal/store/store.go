// Package store keeps bide's recordings and scores in one DynamoDB table.
//
// Why DynamoDB: every read bide makes is a key lookup or a key range. "Every
// vehicle snapshot of service day D, in time order" is one partition read in
// sort-key order; "the newest snapshot" is the same read backwards, limit 1;
// "the last few scored days" is one more. Nothing needs a join. TTL expires
// old snapshots for free, and the always-free tier (25 GB, 25 provisioned
// read and write units) holds 30 days of recordings with no server to run.
//
// Items:
//
//	pk "vp#2026-12-16"  sk <feed ts>  z <gzipped protobuf>     ttl  vehicle snapshot
//	pk "tu#2026-12-16"  sk <feed ts>  z <gzipped compact JSON> ttl  trip-update snapshot
//	pk "day"            sk 20261216   summary <JSON>                scored service day
//
// Partitioning snapshots by service day spreads writes over a new partition
// each day and makes the nightly scorer's read a single Query per feed.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/tejalgoyal2/bide-aws/internal/svcday"
)

// Retention is how long snapshots live before TTL removes them.
const Retention = 30 * 24 * time.Hour

// Feed names a recorded feed.
type Feed string

const (
	Vehicles Feed = "vp"
	Trips    Feed = "tu"
)

// API is the subset of the DynamoDB client the store uses, so tests can
// point it at DynamoDB Local.
type API interface {
	PutItem(context.Context, *dynamodb.PutItemInput, ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error)
	Query(context.Context, *dynamodb.QueryInput, ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error)
}

// Store reads and writes one table.
type Store struct {
	DB    API
	Table string
}

// Snapshot is one stored snapshot, still gzipped.
type Snapshot struct {
	TS int64
	Z  []byte
}

func snapKey(f Feed, day string) string { return string(f) + "#" + day }

// PutSnapshot stores one snapshot. Writing the same feed timestamp twice
// overwrites the same item, so a retried or overlapping poll is harmless.
func (s *Store) PutSnapshot(ctx context.Context, f Feed, ts int64, z []byte) error {
	_, err := s.DB.PutItem(ctx, &dynamodb.PutItemInput{
		TableName: &s.Table,
		Item: map[string]types.AttributeValue{
			"pk":  &types.AttributeValueMemberS{Value: snapKey(f, svcday.Of(ts))},
			"sk":  num(ts),
			"z":   &types.AttributeValueMemberB{Value: z},
			"ttl": num(ts + int64(Retention/time.Second)),
		},
	})
	return err
}

// Snapshots returns a service day's snapshots of one feed with from <= ts < to,
// in time order. A day's window can reach into the next date's partition on
// the night the clocks spring forward, so both are read.
func (s *Store) Snapshots(ctx context.Context, f Feed, date string, from, to int64) ([]Snapshot, error) {
	var out []Snapshot
	for _, day := range []string{date, svcday.Next(date)} {
		in := &dynamodb.QueryInput{
			TableName:              &s.Table,
			KeyConditionExpression: aws.String("pk = :pk AND sk BETWEEN :from AND :to"),
			ExpressionAttributeValues: map[string]types.AttributeValue{
				":pk":   &types.AttributeValueMemberS{Value: snapKey(f, day)},
				":from": num(from),
				":to":   num(to - 1),
			},
		}
		for {
			res, err := s.DB.Query(ctx, in)
			if err != nil {
				return nil, fmt.Errorf("query %s %s: %w", f, day, err)
			}
			for _, it := range res.Items {
				ts, err := getNum(it, "sk")
				if err != nil {
					return nil, err
				}
				z, ok := it["z"].(*types.AttributeValueMemberB)
				if !ok {
					return nil, errors.New("snapshot without body")
				}
				out = append(out, Snapshot{TS: ts, Z: z.Value})
			}
			if len(res.LastEvaluatedKey) == 0 {
				break
			}
			in.ExclusiveStartKey = res.LastEvaluatedKey
		}
	}
	return out, nil
}

// Latest returns the newest snapshot of a feed, looking back into the previous
// service day when today's has none yet (just after 3 am).
func (s *Store) Latest(ctx context.Context, f Feed, now time.Time) (*Snapshot, error) {
	day := svcday.Of(now.Unix())
	for i := 0; i < 2; i++ {
		res, err := s.DB.Query(ctx, &dynamodb.QueryInput{
			TableName:                 &s.Table,
			KeyConditionExpression:    aws.String("pk = :pk"),
			ExpressionAttributeValues: map[string]types.AttributeValue{":pk": &types.AttributeValueMemberS{Value: snapKey(f, day)}},
			ScanIndexForward:          aws.Bool(false),
			Limit:                     aws.Int32(1),
		})
		if err != nil {
			return nil, err
		}
		if len(res.Items) == 1 {
			ts, err := getNum(res.Items[0], "sk")
			if err != nil {
				return nil, err
			}
			z, _ := res.Items[0]["z"].(*types.AttributeValueMemberB)
			if z == nil {
				return nil, errors.New("snapshot without body")
			}
			return &Snapshot{TS: ts, Z: z.Value}, nil
		}
		t, _ := time.ParseInLocation("2006-01-02", day, svcday.Zone)
		day = t.AddDate(0, 0, -1).Format("2006-01-02")
	}
	return nil, nil
}

// PutDay stores a scored service day's summary (any JSON-encodable value).
func (s *Store) PutDay(ctx context.Context, date string, summary any) error {
	b, err := json.Marshal(summary)
	if err != nil {
		return err
	}
	_, err = s.DB.PutItem(ctx, &dynamodb.PutItemInput{
		TableName: &s.Table,
		Item: map[string]types.AttributeValue{
			"pk":      &types.AttributeValueMemberS{Value: "day"},
			"sk":      num(dateKey(date)),
			"summary": &types.AttributeValueMemberS{Value: string(b)},
		},
	})
	return err
}

// Days returns up to limit scored days before date (all days when date is
// empty), newest first, as {"date": ..., ...summary} objects like bide's
// /api/scores.
func (s *Store) Days(ctx context.Context, before string, limit int32) ([]map[string]any, error) {
	in := &dynamodb.QueryInput{
		TableName:                 &s.Table,
		KeyConditionExpression:    aws.String("pk = :pk"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":pk": &types.AttributeValueMemberS{Value: "day"}},
		ScanIndexForward:          aws.Bool(false),
		Limit:                     aws.Int32(limit),
	}
	if before != "" {
		in.KeyConditionExpression = aws.String("pk = :pk AND sk < :before")
		in.ExpressionAttributeValues[":before"] = num(dateKey(before))
	}
	var items []map[string]types.AttributeValue
	for int32(len(items)) < limit {
		res, err := s.DB.Query(ctx, in)
		if err != nil {
			return nil, err
		}
		items = append(items, res.Items...)
		if len(res.LastEvaluatedKey) == 0 {
			break
		}
		in.ExclusiveStartKey = res.LastEvaluatedKey
	}
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		k, err := getNum(it, "sk")
		if err != nil {
			return nil, err
		}
		sv, _ := it["summary"].(*types.AttributeValueMemberS)
		if sv == nil {
			continue
		}
		d := map[string]any{}
		if err := json.Unmarshal([]byte(sv.Value), &d); err != nil {
			return nil, err
		}
		ks := strconv.FormatInt(k, 10)
		d["date"] = ks[:4] + "-" + ks[4:6] + "-" + ks[6:]
		out = append(out, d)
	}
	return out, nil
}

func dateKey(date string) int64 {
	k, _ := strconv.ParseInt(strings.ReplaceAll(date, "-", ""), 10, 64)
	return k
}

func num(v int64) types.AttributeValue {
	return &types.AttributeValueMemberN{Value: strconv.FormatInt(v, 10)}
}

func getNum(it map[string]types.AttributeValue, k string) (int64, error) {
	n, ok := it[k].(*types.AttributeValueMemberN)
	if !ok {
		return 0, fmt.Errorf("item without numeric %s", k)
	}
	return strconv.ParseInt(n.Value, 10, 64)
}
