package models

import "time"

// The content review desk: drafts of social posts wait here until the owner has
// looked at each one and approved it, denied it or asked for a change. The
// documents are temporary. The sync client removes them once a post is done.

const (
	ReviewPending  = "pending"
	ReviewApproved = "approved"
	ReviewChanges  = "changes"
	ReviewDenied   = "denied"
)

// ReviewMedia points at an image or video in the review_media collection. Hash
// is the SHA-256 of the bytes and doubles as an unguessable address.
type ReviewMedia struct {
	Kind   string `bson:"kind" json:"kind"` // image or video
	Hash   string `bson:"hash" json:"hash"`
	Poster string `bson:"poster,omitempty" json:"poster,omitempty"`
	Alt    string `bson:"alt,omitempty" json:"alt,omitempty"`
	Width  int    `bson:"width" json:"width"`
	Height int    `bson:"height" json:"height"`
	Part   int    `bson:"part,omitempty" json:"part,omitempty"` // which post of a thread shows it, from 0
}

type ReviewText struct {
	Label string `bson:"label" json:"label"`
	Text  string `bson:"text" json:"text"`
}

// ReviewContent is everything the sync client owns. Revision is a hash of what
// the owner sees, so a decision always belongs to one exact version of a post.
type ReviewContent struct {
	Title       string        `bson:"title" json:"title"`
	Platform    string        `bson:"platform" json:"platform"`
	Format      string        `bson:"format" json:"format"`
	Pillar      string        `bson:"pillar" json:"pillar"`
	Date        string        `bson:"date" json:"date"` // YYYY-MM-DD, empty when there is no slot yet
	Source      string        `bson:"source" json:"source"`
	BoardStatus string        `bson:"board_status" json:"board_status"`
	Parts       []string      `bson:"parts" json:"parts"` // caption, or one entry per post in a thread
	Article     string        `bson:"article,omitempty" json:"article,omitempty"`
	Slides      []string      `bson:"slides" json:"slides"`
	Extra       []ReviewText  `bson:"extra" json:"extra"`
	Media       []ReviewMedia `bson:"media" json:"media"`
	MediaState  string        `bson:"media_state" json:"media_state"` // final, storyboard, missing or none
	MediaNote   string        `bson:"media_note" json:"media_note"`
	Needs       string        `bson:"needs" json:"needs"`
	Unfinished  string        `bson:"unfinished" json:"unfinished"` // why the post is not done yet, or empty
	Questions   []string      `bson:"questions" json:"questions"`
	ChatYes     string        `bson:"chat_yes" json:"chat_yes"`
	Revision    string        `bson:"revision" json:"revision"`
}

type ReviewDecision struct {
	Status    string    `bson:"status" json:"status"`
	Comment   string    `bson:"comment" json:"comment"`
	Revision  string    `bson:"revision" json:"revision"`
	DecidedAt time.Time `bson:"decided_at" json:"decided_at"`
}

// ReviewSeen is the answer the owner had on screen when they gave a new one. At
// is zero when there was none. Nil means the caller does not say.
type ReviewSeen struct{ At time.Time }

type ReviewPost struct {
	ID            string `bson:"_id" json:"id"`
	ReviewContent `bson:",inline"`
	Decision      *ReviewDecision  `bson:"decision,omitempty" json:"decision,omitempty"`
	History       []ReviewDecision `bson:"history,omitempty" json:"history,omitempty"`
	UpdatedAt     time.Time        `bson:"updated_at" json:"updated_at"`
}

// Status is the decision that counts today. A decision made on an older version
// does not carry over: once the content changes the owner has to look again.
func (p ReviewPost) Status() string {
	if p.Decision == nil || p.Decision.Revision != p.Revision {
		return ReviewPending
	}
	return p.Decision.Status
}

type ReviewMediaFile struct {
	Hash      string    `bson:"_id"`
	Type      string    `bson:"type"`
	Data      []byte    `bson:"data"`
	CreatedAt time.Time `bson:"created_at"`
}
