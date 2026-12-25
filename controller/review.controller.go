package controller

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/MishraShardendu22/database"
	"github.com/MishraShardendu22/middleware"
	"github.com/MishraShardendu22/models"
	"github.com/MishraShardendu22/util"
	"github.com/gofiber/fiber/v2"
)

const (
	reviewMaxComment = 2000
	reviewMaxPosts   = 100
	reviewMaxHashes  = 2000
	reviewTimeout    = 20 * time.Second
	reviewWriteTime  = 2 * time.Minute // for one part of a video. A player stops reading when it has enough
)

var (
	reviewIDPattern   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
	reviewHashPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
	reviewDatePattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	reviewMediaTypes  = map[string]bool{
		"image/webp": true, "image/png": true, "image/jpeg": true, "video/mp4": true,
		"application/octet-stream": true, // one part of a video
	}
)

const (
	// reviewPartsType marks an upload that is not a file but the list of parts of one.
	reviewPartsType = "application/vnd.review.parts+json"
	reviewMaxParts  = 500
	// reviewOpenRange limits the answer to "from here to the end". A player asks
	// for more when it needs more, so nobody holds a long answer open.
	reviewOpenRange = 16 << 20
)

// ReviewStore is the storage the review desk needs.
type ReviewStore interface {
	Posts(ctx context.Context) ([]models.ReviewPost, error)
	Decide(ctx context.Context, id string, d models.ReviewDecision, seen *models.ReviewSeen) error
	Save(ctx context.Context, posts []models.ReviewPost) error
	Remove(ctx context.Context, ids []string) (int64, error)
	MissingMedia(ctx context.Context, hashes []string) ([]string, error)
	PutMedia(ctx context.Context, f models.ReviewMediaFile) error
	GetMedia(ctx context.Context, hash string) (*models.ReviewMediaFile, error)
	MediaSizes(ctx context.Context, hashes []string) (map[string]int, error)
	PruneMedia(ctx context.Context) (int64, error)
	Usage(ctx context.Context) (models.ReviewUsage, error)
}

type ReviewController struct {
	Store ReviewStore
	// Secret signs the media pass that comes with the list.
	Secret string
}

type reviewPostView struct {
	models.ReviewPost
	Status string `json:"status"`
}

func reviewFail(c *fiber.Ctx, err error) error {
	slog.Error("review desk", "path", c.Path(), "error", err)
	return util.ResponseAPI(c, fiber.StatusInternalServerError, "The review desk could not reach its database", nil, "")
}

func reviewContext(c *fiber.Ctx) (context.Context, context.CancelFunc) {
	return context.WithTimeout(c.Context(), reviewTimeout)
}

// List returns every post on the desk. There are a few hundred short documents,
// so the page loads them once and filters on its own.
func (r ReviewController) List(c *fiber.Ctx) error {
	ctx, cancel := reviewContext(c)
	defer cancel()
	posts, err := r.Store.Posts(ctx)
	if err != nil {
		return reviewFail(c, err)
	}
	out := make([]reviewPostView, len(posts))
	for i, p := range posts {
		out[i] = reviewPostView{ReviewPost: p, Status: p.Status()}
	}
	c.Set(fiber.HeaderCacheControl, "no-store")
	return util.ResponseAPI(c, fiber.StatusOK, "Review posts fetched successfully", fiber.Map{
		"posts":       out,
		"media_token": middleware.ReviewMediaToken(r.Secret, time.Now()),
	}, "")
}

func (r ReviewController) Decide(c *fiber.Ctx) error {
	id := c.Params("id")
	var req struct {
		Status   string `json:"status"`
		Comment  string `json:"comment"`
		Revision string `json:"revision"`
		// Previous is the decided_at of the answer on screen, or "" for none.
		Previous *string `json:"previous"`
	}
	if !reviewIDPattern.MatchString(id) || c.BodyParser(&req) != nil || req.Revision == "" {
		return util.ResponseAPI(c, fiber.StatusBadRequest, "Invalid request body", nil, "")
	}
	req.Comment = strings.TrimSpace(req.Comment)
	switch req.Status {
	case models.ReviewPending, models.ReviewApproved, models.ReviewDenied:
	case models.ReviewChanges:
		if req.Comment == "" {
			return util.ResponseAPI(c, fiber.StatusBadRequest, "Say what should change", nil, "")
		}
	default:
		return util.ResponseAPI(c, fiber.StatusBadRequest, "status must be approved, denied, changes or pending", nil, "")
	}
	if utf8.RuneCountInString(req.Comment) > reviewMaxComment {
		return util.ResponseAPI(c, fiber.StatusBadRequest, fmt.Sprintf("The note is longer than %d characters", reviewMaxComment), nil, "")
	}

	var seen *models.ReviewSeen
	if req.Previous != nil {
		seen = &models.ReviewSeen{}
		if *req.Previous != "" {
			at, err := time.Parse(time.RFC3339, *req.Previous)
			if err != nil {
				return util.ResponseAPI(c, fiber.StatusBadRequest, "previous must be a time or empty", nil, "")
			}
			seen.At = at.UTC()
		}
	}

	d := models.ReviewDecision{
		Status:    req.Status,
		Comment:   req.Comment,
		Revision:  req.Revision,
		DecidedAt: time.Now().UTC().Truncate(time.Millisecond),
	}
	ctx, cancel := reviewContext(c)
	defer cancel()
	switch err := r.Store.Decide(ctx, id, d, seen); {
	case errors.Is(err, database.ErrReviewNotFound):
		return util.ResponseAPI(c, fiber.StatusNotFound, "This post is no longer on the review desk", nil, "")
	case errors.Is(err, database.ErrReviewStale):
		return util.ResponseAPI(c, fiber.StatusConflict, "This post or its answer changed while you had it open. Reload and look again", nil, "")
	case err != nil:
		return reviewFail(c, err)
	}
	return util.ResponseAPI(c, fiber.StatusOK, "Decision saved", d, "")
}

// Decisions is what the sync client reads back: answers, without the content.
func (r ReviewController) Decisions(c *fiber.Ctx) error {
	ctx, cancel := reviewContext(c)
	defer cancel()
	posts, err := r.Store.Posts(ctx)
	if err != nil {
		return reviewFail(c, err)
	}
	out := make([]fiber.Map, len(posts))
	for i, p := range posts {
		out[i] = fiber.Map{"id": p.ID, "revision": p.Revision, "status": p.Status(), "decision": p.Decision, "history": p.History}
	}
	return util.ResponseAPI(c, fiber.StatusOK, "Decisions fetched successfully", fiber.Map{"posts": out}, "")
}

func validReviewPost(p models.ReviewPost) string {
	switch {
	case !reviewIDPattern.MatchString(p.ID):
		return "bad id"
	case p.Title == "" || p.Platform == "" || p.Revision == "":
		return "title, platform and revision are required"
	case p.Date != "" && !reviewDatePattern.MatchString(p.Date):
		return "date must be YYYY-MM-DD"
	}
	for _, m := range p.Media {
		if !reviewHashPattern.MatchString(m.Hash) || (m.Poster != "" && !reviewHashPattern.MatchString(m.Poster)) {
			return "bad media hash"
		}
	}
	return ""
}

func (r ReviewController) Sync(c *fiber.Ctx) error {
	var req struct {
		Posts []models.ReviewPost `json:"posts"`
	}
	if err := c.BodyParser(&req); err != nil {
		return util.ResponseAPI(c, fiber.StatusBadRequest, "Invalid request body", nil, "")
	}
	if len(req.Posts) == 0 || len(req.Posts) > reviewMaxPosts {
		return util.ResponseAPI(c, fiber.StatusBadRequest, fmt.Sprintf("Send 1 to %d posts at a time", reviewMaxPosts), nil, "")
	}
	for _, p := range req.Posts {
		if why := validReviewPost(p); why != "" {
			return util.ResponseAPI(c, fiber.StatusBadRequest, fmt.Sprintf("%q: %s", p.ID, why), nil, "")
		}
	}
	ctx, cancel := reviewContext(c)
	defer cancel()
	if err := r.Store.Save(ctx, req.Posts); err != nil {
		return reviewFail(c, err)
	}
	return util.ResponseAPI(c, fiber.StatusOK, "Posts saved", fiber.Map{"saved": len(req.Posts)}, "")
}

// Remove takes finished posts off the desk and frees the media they used.
func (r ReviewController) Remove(c *fiber.Ctx) error {
	var req struct {
		IDs []string `json:"ids"`
	}
	if err := c.BodyParser(&req); err != nil || len(req.IDs) > reviewMaxHashes {
		return util.ResponseAPI(c, fiber.StatusBadRequest, "Invalid request body", nil, "")
	}
	ctx, cancel := reviewContext(c)
	defer cancel()
	var posts int64
	if len(req.IDs) > 0 {
		var err error
		if posts, err = r.Store.Remove(ctx, req.IDs); err != nil {
			return reviewFail(c, err)
		}
	}
	media, err := r.Store.PruneMedia(ctx)
	if err != nil {
		return reviewFail(c, err)
	}
	return util.ResponseAPI(c, fiber.StatusOK, "Review desk cleaned", fiber.Map{"posts": posts, "media": media}, "")
}

func (r ReviewController) MissingMedia(c *fiber.Ctx) error {
	var req struct {
		Hashes []string `json:"hashes"`
	}
	if err := c.BodyParser(&req); err != nil || len(req.Hashes) == 0 || len(req.Hashes) > reviewMaxHashes {
		return util.ResponseAPI(c, fiber.StatusBadRequest, "Invalid request body", nil, "")
	}
	ctx, cancel := reviewContext(c)
	defer cancel()
	missing, err := r.Store.MissingMedia(ctx, req.Hashes)
	if err != nil {
		return reviewFail(c, err)
	}
	return util.ResponseAPI(c, fiber.StatusOK, "Checked", fiber.Map{"missing": missing}, "")
}

func (r ReviewController) PutMedia(c *fiber.Ctx) error {
	hash := c.Params("hash")
	kind := c.Get(fiber.HeaderContentType)
	if !reviewHashPattern.MatchString(hash) || (!reviewMediaTypes[kind] && kind != reviewPartsType) {
		return util.ResponseAPI(c, fiber.StatusBadRequest, "Unknown media type or bad hash", nil, "")
	}
	sum := sha256.Sum256(c.Body())
	if hex.EncodeToString(sum[:]) != hash {
		return util.ResponseAPI(c, fiber.StatusBadRequest, "The hash does not match the file", nil, "")
	}
	ctx, cancel := reviewContext(c)
	defer cancel()
	f := models.ReviewMediaFile{Hash: hash, Type: kind, Data: c.Body(), CreatedAt: time.Now().UTC()}
	if kind == reviewPartsType {
		var why string
		var err error
		if f.Type, f.Parts, why, err = r.readParts(ctx, c.Body()); err != nil {
			return reviewFail(c, err)
		} else if why != "" {
			return util.ResponseAPI(c, fiber.StatusBadRequest, why, nil, "")
		}
		f.Data = nil
	}
	if err := r.Store.PutMedia(ctx, f); err != nil {
		return reviewFail(c, err)
	}
	return util.ResponseAPI(c, fiber.StatusCreated, "Media saved", nil, "")
}

// readParts checks a list of parts. Every part must be here already, so the desk
// never points at a video with a hole in it. The sizes come from the stored
// files, not from the caller.
func (r ReviewController) readParts(ctx context.Context, body []byte) (kind string, parts []models.ReviewMediaPart, why string, err error) {
	var req struct {
		Type  string   `json:"type"`
		Parts []string `json:"parts"`
	}
	if json.Unmarshal(body, &req) != nil || req.Type != "video/mp4" || len(req.Parts) == 0 || len(req.Parts) > reviewMaxParts {
		return "", nil, fmt.Sprintf("Send the type video/mp4 and 1 to %d parts", reviewMaxParts), nil
	}
	sizes, err := r.Store.MediaSizes(ctx, req.Parts)
	if err != nil {
		return "", nil, "", err
	}
	for _, h := range req.Parts {
		if sizes[h] == 0 {
			return "", nil, "Upload every part first", nil
		}
		parts = append(parts, models.ReviewMediaPart{Hash: h, Size: sizes[h]})
	}
	return req.Type, parts, "", nil
}

// Usage tells the sync client how full the database is, before it uploads more.
func (r ReviewController) Usage(c *fiber.Ctx) error {
	ctx, cancel := reviewContext(c)
	defer cancel()
	u, err := r.Store.Usage(ctx)
	if err != nil {
		return reviewFail(c, err)
	}
	return util.ResponseAPI(c, fiber.StatusOK, "Measured", u, "")
}

// GetMedia sends one draft picture or video. ReviewMediaMiddleware guards it.
func (r ReviewController) GetMedia(c *fiber.Ctx) error {
	hash := c.Params("hash")
	if !reviewHashPattern.MatchString(hash) {
		return c.SendStatus(fiber.StatusNotFound)
	}
	ctx, cancel := reviewContext(c)
	defer cancel()
	f, err := r.Store.GetMedia(ctx, hash)
	if errors.Is(err, database.ErrReviewNotFound) {
		return c.SendStatus(fiber.StatusNotFound)
	}
	if err != nil {
		slog.Error("review media", "error", err)
		return c.SendStatus(fiber.StatusInternalServerError)
	}
	c.Set(fiber.HeaderContentType, f.Type)
	c.Set(fiber.HeaderCacheControl, "private, max-age=31536000, immutable")
	c.Set(fiber.HeaderXContentTypeOptions, "nosniff")
	c.Set("X-Robots-Tag", "noindex")
	c.Set(fiber.HeaderAcceptRanges, "bytes")

	header, size := c.Get(fiber.HeaderRange), f.Size()
	start, end, partial, ok := byteRange(header, size)
	if !ok {
		c.Set(fiber.HeaderContentRange, fmt.Sprintf("bytes */%d", size))
		return c.SendStatus(fiber.StatusRequestedRangeNotSatisfiable)
	}
	if partial && len(f.Parts) > 0 && strings.HasSuffix(header, "-") {
		end = min(end, start+reviewOpenRange-1)
	}
	if partial {
		c.Status(fiber.StatusPartialContent)
		c.Set(fiber.HeaderContentRange, fmt.Sprintf("bytes %d-%d/%d", start, end, size))
	}
	if len(f.Parts) == 0 {
		return c.Send(f.Data[start : end+1])
	}
	if c.Method() == fiber.MethodHead {
		c.Response().SkipBody = true
		c.Response().Header.SetContentLength(end - start + 1)
		return nil
	}
	body := &partReader{store: r.Store, parts: f.Parts, skip: start, left: end - start + 1, conn: c.Context().Conn()}
	if err := body.next(); err != nil { // while an error can still be told
		slog.Error("review media", "error", err)
		c.Response().Header.Del(fiber.HeaderContentRange)
		c.Set(fiber.HeaderCacheControl, "no-store") // or the browser keeps the error as long as the video
		return c.SendStatus(fiber.StatusInternalServerError)
	}
	return c.SendStream(body, body.left)
}

// partReader reads a range of a video that is stored in parts. While one part is
// sent it loads the next one, because the database is slower than the visitor. It
// never holds more than these two, whatever the length of the video.
type partReader struct {
	store ReviewStore
	parts []models.ReviewMediaPart
	skip  int // bytes to leave out before the first one that is wanted
	left  int // bytes still to send
	buf   []byte
	ahead chan loadedPart
	conn  net.Conn
}

type loadedPart struct {
	data []byte
	err  error
}

// load starts to read the next part.
func (p *partReader) load() {
	p.ahead = make(chan loadedPart, 1) // so nothing waits forever when the visitor leaves
	if len(p.parts) == 0 {
		p.ahead <- loadedPart{err: io.ErrUnexpectedEOF}
		return
	}
	go func(part models.ReviewMediaPart, out chan<- loadedPart) {
		// The handler has returned by now, so its context cannot be used.
		ctx, cancel := context.WithTimeout(context.Background(), reviewTimeout)
		defer cancel()
		f, err := p.store.GetMedia(ctx, part.Hash)
		if err == nil && len(f.Data) != part.Size {
			err = fmt.Errorf("part %s has %d bytes, want %d", part.Hash, len(f.Data), part.Size)
		}
		if err != nil {
			out <- loadedPart{err: err}
			return
		}
		out <- loadedPart{data: f.Data}
	}(p.parts[0], p.ahead)
	p.parts = p.parts[1:]
}

func (p *partReader) next() error {
	if p.ahead == nil {
		for len(p.parts) > 0 && p.skip >= p.parts[0].Size {
			p.skip -= p.parts[0].Size
			p.parts = p.parts[1:]
		}
		p.load()
	}
	got := <-p.ahead
	if got.err != nil {
		return got.err
	}
	p.buf, p.skip = got.data[p.skip:], 0
	if len(p.buf) < p.left {
		p.load()
	}
	// The server's write limit is meant for a whole answer. Here it counts per part.
	return p.conn.SetWriteDeadline(time.Now().Add(reviewWriteTime))
}

func (p *partReader) Read(b []byte) (int, error) {
	if p.left == 0 {
		return 0, io.EOF
	}
	if len(p.buf) == 0 {
		if err := p.next(); err != nil {
			slog.Error("review media", "error", err)
			return 0, err
		}
	}
	n := copy(b, p.buf[:min(len(p.buf), p.left)])
	p.buf, p.left = p.buf[n:], p.left-n
	return n, nil
}

// byteRange reads a single "bytes=a-b" range. Safari refuses to play a video
// from a server without range support. Anything else gets the whole file, which
// the HTTP spec allows; ok is false only for a range outside the file.
func byteRange(header string, size int) (start, end int, partial, ok bool) {
	spec, found := strings.CutPrefix(header, "bytes=")
	from, to, dash := strings.Cut(spec, "-")
	if !found || !dash || strings.Contains(spec, ",") {
		return 0, size - 1, false, true
	}
	if from == "" { // the last n bytes
		n, err := strconv.Atoi(to)
		if err != nil {
			return 0, size - 1, false, true
		}
		if n <= 0 || size == 0 {
			return 0, 0, false, false
		}
		return max(size-n, 0), size - 1, true, true
	}
	start, err := strconv.Atoi(from)
	if err != nil {
		return 0, size - 1, false, true
	}
	end = size - 1
	if to != "" {
		n, err := strconv.Atoi(to)
		if err != nil || n < start {
			return 0, size - 1, false, true
		}
		end = min(n, size-1)
	}
	if start >= size {
		return 0, 0, false, false
	}
	return start, end, true, true
}
