package database

import (
	"context"
	"errors"
	"time"

	"github.com/MishraShardendu22/models"
	"github.com/kamva/mgm/v3"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

var (
	ErrReviewNotFound = errors.New("review post not found")
	ErrReviewStale    = errors.New("review post changed since it was opened")
)

// MongoReviewStore keeps the review desk in the portfolio database, in two
// collections of its own.
type MongoReviewStore struct{}

func (MongoReviewStore) posts() *mongo.Collection {
	return mgm.CollectionByName("review_posts").Collection
}

func (MongoReviewStore) media() *mongo.Collection {
	return mgm.CollectionByName("review_media").Collection
}

func (s MongoReviewStore) Posts(ctx context.Context) ([]models.ReviewPost, error) {
	cur, err := s.posts().Find(ctx, bson.M{}, options.Find().SetSort(bson.D{{Key: "date", Value: 1}, {Key: "_id", Value: 1}}))
	if err != nil {
		return nil, err
	}
	out := []models.ReviewPost{}
	return out, cur.All(ctx, &out)
}

// Decide stores the owner's answer only if the post is still the version they
// looked at, and still has the answer they saw. So an old request that arrives
// late cannot replace a newer answer. It is one update, so nothing can slip in.
func (s MongoReviewStore) Decide(ctx context.Context, id string, d models.ReviewDecision, seen *models.ReviewSeen) error {
	filter := bson.M{"_id": id, "revision": d.Revision}
	if seen != nil && seen.At.IsZero() {
		filter["decision"] = nil
	} else if seen != nil {
		filter["decision.decided_at"] = seen.At
	}
	res, err := s.posts().UpdateOne(ctx,
		filter,
		bson.M{
			"$set":  bson.M{"decision": d},
			"$push": bson.M{"history": bson.M{"$each": bson.A{d}, "$slice": -50}},
		})
	if err != nil {
		return err
	}
	if res.MatchedCount > 0 {
		return nil
	}
	n, err := s.posts().CountDocuments(ctx, bson.M{"_id": id})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrReviewNotFound
	}
	return ErrReviewStale
}

// Save writes content only. Decisions and history are never part of the update.
func (s MongoReviewStore) Save(ctx context.Context, posts []models.ReviewPost) error {
	if len(posts) == 0 {
		return nil
	}
	now := time.Now().UTC()
	ops := make([]mongo.WriteModel, 0, len(posts))
	for _, p := range posts {
		raw, err := bson.Marshal(p.ReviewContent)
		if err != nil {
			return err
		}
		set := bson.M{}
		if err := bson.Unmarshal(raw, &set); err != nil {
			return err
		}
		set["article"] = p.Article // omitted when empty, but must still clear an old one
		set["updated_at"] = now
		ops = append(ops, mongo.NewUpdateOneModel().
			SetFilter(bson.M{"_id": p.ID}).
			SetUpdate(bson.M{"$set": set}).
			SetUpsert(true))
	}
	_, err := s.posts().BulkWrite(ctx, ops, options.BulkWrite().SetOrdered(false))
	return err
}

func (s MongoReviewStore) Remove(ctx context.Context, ids []string) (int64, error) {
	res, err := s.posts().DeleteMany(ctx, bson.M{"_id": bson.M{"$in": ids}})
	if err != nil {
		return 0, err
	}
	return res.DeletedCount, nil
}

func (s MongoReviewStore) MissingMedia(ctx context.Context, hashes []string) ([]string, error) {
	found, err := s.media().Distinct(ctx, "_id", bson.M{"_id": bson.M{"$in": hashes}})
	if err != nil {
		return nil, err
	}
	have := make(map[string]bool, len(found))
	for _, h := range found {
		if hash, ok := h.(string); ok {
			have[hash] = true
		}
	}
	missing := []string{}
	for _, h := range hashes {
		if !have[h] {
			missing = append(missing, h)
		}
	}
	return missing, nil
}

func (s MongoReviewStore) PutMedia(ctx context.Context, f models.ReviewMediaFile) error {
	_, err := s.media().ReplaceOne(ctx, bson.M{"_id": f.Hash}, f, options.Replace().SetUpsert(true))
	return err
}

func (s MongoReviewStore) GetMedia(ctx context.Context, hash string) (*models.ReviewMediaFile, error) {
	var f models.ReviewMediaFile
	err := s.media().FindOne(ctx, bson.M{"_id": hash}).Decode(&f)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrReviewNotFound
	}
	if err != nil {
		return nil, err
	}
	return &f, nil
}

// MediaSizes returns the size of each of these files that is stored whole.
func (s MongoReviewStore) MediaSizes(ctx context.Context, hashes []string) (map[string]int, error) {
	cur, err := s.media().Aggregate(ctx, bson.A{
		bson.M{"$match": bson.M{"_id": bson.M{"$in": hashes}, "data": bson.M{"$exists": true}}},
		bson.M{"$project": bson.M{"size": bson.M{"$binarySize": "$data"}}},
	})
	if err != nil {
		return nil, err
	}
	var rows []struct {
		Hash string `bson:"_id"`
		Size int    `bson:"size"`
	}
	if err := cur.All(ctx, &rows); err != nil {
		return nil, err
	}
	out := make(map[string]int, len(rows))
	for _, r := range rows {
		out[r.Hash] = r.Size
	}
	return out, nil
}

// Usage measures what the free plan counts: data and indexes, over all databases.
func (s MongoReviewStore) Usage(ctx context.Context) (models.ReviewUsage, error) {
	var out models.ReviewUsage
	own := s.media().Database()
	var media struct {
		Count float64 `bson:"count"`
		Size  float64 `bson:"size"`
	}
	if err := own.RunCommand(ctx, bson.D{{Key: "collStats", Value: s.media().Name()}}).Decode(&media); err != nil {
		return out, err
	}
	out.MediaFiles, out.MediaBytes = int64(media.Count), int64(media.Size)
	names, err := own.Client().ListDatabaseNames(ctx, bson.M{})
	if err != nil { // this login may only see its own database
		names, out.Unread = []string{own.Name()}, 1
	}
	for _, name := range names {
		if name == "admin" || name == "local" || name == "config" {
			continue
		}
		var stats struct {
			DataSize  float64 `bson:"dataSize"`
			IndexSize float64 `bson:"indexSize"`
		}
		if err := own.Client().Database(name).RunCommand(ctx, bson.M{"dbStats": 1}).Decode(&stats); err != nil {
			if name == own.Name() {
				return out, err
			}
			out.Unread++
			continue
		}
		out.Databases++
		out.TotalBytes += int64(stats.DataSize + stats.IndexSize)
	}
	return out, nil
}

// PruneMedia drops files no post uses any more. Files from the last hour stay,
// because a sync uploads media before it saves the posts that point at it.
func (s MongoReviewStore) PruneMedia(ctx context.Context) (int64, error) {
	used := bson.A{}
	for _, field := range []string{"media.hash", "media.poster"} {
		values, err := s.posts().Distinct(ctx, field, bson.M{})
		if err != nil {
			return 0, err
		}
		used = append(used, values...)
	}
	parts, err := s.media().Distinct(ctx, "parts.hash", bson.M{"_id": bson.M{"$in": used}})
	if err != nil {
		return 0, err
	}
	used = append(used, parts...)
	res, err := s.media().DeleteMany(ctx, bson.M{
		"_id":        bson.M{"$nin": used},
		"created_at": bson.M{"$lt": time.Now().UTC().Add(-time.Hour)},
	})
	if err != nil {
		return 0, err
	}
	return res.DeletedCount, nil
}
