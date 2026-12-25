package database

import (
	"context"
	"errors"

	"github.com/MishraShardendu22/models"
	"github.com/kamva/mgm/v3"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

const usageRecordID = "total"

var (
	ErrUsageNotFound = errors.New("no Claude usage stored yet")
	ErrUsageStale    = errors.New("the stored Claude usage changed since it was read")
)

// MongoUsageStore keeps the Claude Code usage in a single document.
type MongoUsageStore struct{}

func (MongoUsageStore) usage() *mongo.Collection {
	return mgm.CollectionByName("claude_usage").Collection
}

func (s MongoUsageStore) Get(ctx context.Context) (*models.ClaudeUsage, error) {
	var u models.ClaudeUsage
	err := s.usage().FindOne(ctx, bson.M{"_id": usageRecordID}).Decode(&u)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrUsageNotFound
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

// Put replaces the record only if it is still the one the caller read, so two
// jobs can never add the same usage twice. A nil old creates it.
func (s MongoUsageStore) Put(ctx context.Context, u models.ClaudeUsage, old *models.ClaudeUsage) error {
	if old == nil {
		_, err := s.usage().InsertOne(ctx, struct {
			ID                 string `bson:"_id"`
			models.ClaudeUsage `bson:",inline"`
		}{usageRecordID, u})
		if mongo.IsDuplicateKeyError(err) {
			return ErrUsageStale
		}
		return err
	}
	res, err := s.usage().ReplaceOne(ctx, bson.M{"_id": usageRecordID, "updated_at": old.UpdatedAt}, u)
	if err != nil {
		return err
	}
	if res.MatchedCount == 0 {
		return ErrUsageStale
	}
	return nil
}
