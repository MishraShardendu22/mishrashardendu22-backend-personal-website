# Portfolio Backend API Documentation

## Overview
This backend provides JWT-protected RESTful endpoints for managing portfolio data including projects, skills, experience, certifications, and volunteer work. Built with Go Fiber framework and MongoDB.

## Base URL
```
http://localhost:8080/api
```

## Authentication

### Admin Authentication
- **POST** `/api/admin/auth`
- **Body**: 
  ```json
  {
    "email": "admin@example.com",
    "password": "your_password",
    "admin_pass": "your_admin_password_from_env"
  }
  ```
- **Response**: Returns JWT token for authenticated requests
- **Wrong login**: 401 with one message for every reason. After 10 wrong tries in 15 minutes a visitor gets 429
- The first login on an empty database creates the account. After that an unknown email is a wrong login

## JWT Protection
All write operations (POST, PUT, DELETE) require JWT authentication.
Include the token in the Authorization header:
```
Authorization: Bearer <your_jwt_token>
```

## Projects API

### Protected Routes (Require JWT)
- **POST** `/api/projects` - Create a new project
- **PUT** `/api/projects/:id` - Update a project
- **DELETE** `/api/projects/:id` - Delete a project

### Public Routes (No JWT required)
- **GET** `/api/public/projects` - Get all projects
- **GET** `/api/public/projects/:id` - Get project by ID

### Project Model
```json
{
  "project_name": "string",
  "small_description": "string",
  "description": "string",
  "skills": ["string"],
  "project_repository": "string",
  "project_live_link": "string",
  "project_video": "string"
}
```

## Skills API

### Protected Routes (Require JWT)
- **POST** `/api/skills` - Create a new skill entry

### Public Routes (No JWT required)
- **GET** `/api/public/skills` - Get all skills

### Skills Model
```json
{
  "technologies": ["string"]
}
```

## Experience API

### Protected Routes (Require JWT)
- **POST** `/api/experience` - Create a new experience
- **PUT** `/api/experience/:id` - Update an experience
- **PATCH** `/api/experience/:id/archive` - Archive an experience

### Public Routes (No JWT required)
- **GET** `/api/public/experience` - Get all experiences
- **GET** `/api/public/experience/:id` - Get experience by ID

### Experience Model
```json
{
  "company_name": "string",
  "position": "string",
  "start_date": "string",
  "end_date": "string",
  "description": "string",
  "technologies": ["string"]
}
```

## Content Review API

Drafts of social posts wait here until the owner approves, denies or asks for a change on the admin site (`/admin/content`). The routes exist only when `JWT_SECRET` and `ADMIN_PASS` are both set.

### Owner (admin login, JWT)
- **GET** `/api/review/posts` - Every post on the desk with its current status, and the `media_token` that opens the media
- **PUT** `/api/review/posts/:id/decision` - Body `{"status": "approved|denied|changes|pending", "comment": "...", "revision": "...", "previous": "<decided_at on screen, or empty>"}`. Returns 409 when the post or its answer changed after it was opened. `previous` may be left out. A decision counts only for the revision it was made on.

### Sync client (`X-Review-Key` header)
- **GET** `/api/review/decisions` - Status, comment and history per post
- **POST** `/api/review/sync` - Add or update up to 100 posts. Never touches decisions
- **POST** `/api/review/remove` - Body `{"ids": [...]}`. Removes finished posts and media nothing uses any more
- **POST** `/api/review/media/missing` - Body `{"hashes": [...]}`. Which files still need an upload
- **PUT** `/api/review/media/:hash` - Raw image or MP4, up to 4 MB, stored under its SHA-256. A bigger MP4 goes up in parts: each part as `application/octet-stream`, then the list `{"type": "video/mp4", "parts": ["<hash>", ...]}` as `application/vnd.review.parts+json`, stored under the SHA-256 of the list. It reads back as one file
- **GET** `/api/review/usage` - Bytes of media and of the whole database server, so the client can stop before the free plan is full

### No login
- **GET** `/api/review/media/:hash?t=<media_token>` - The file. An `<img>` cannot send a header, so the list hands out a signed pass (`media_token`) that lasts one to two days. The sync client can use its key instead. Supports `Range`. A video in parts answers an open range (`bytes=n-`) with at most 16 MB, and the player asks for the rest

## Claude Usage API

The running total of Claude Code usage shown on the portfolio's `/claude` page. MongoDB holds one record (`claude_usage`, `_id: "total"`), updated in place every night.

- **GET** `/api/claude/usage` - Public. Totals, tokens per model and usage per day. 404 until the first update
- **PUT** `/api/claude/usage` - `X-Usage-Key` header. Body `{"previous": "<updatedAt of the record it adds to, or null>", "usage": {...}}`. Returns 409 when the stored record is not `previous`, and 422 when the update would lower anything already counted. The server computes `totals.tokens`

## Design Decisions

### Why No Delete for Experience?
- **Historical Value**: Work experiences are career milestones that should be preserved
- **Portfolio Purpose**: Even old experiences add value to a professional portfolio
- **Reference Value**: Past experiences might be referenced in the future
- **Alternative**: Use the archive endpoint instead of deletion

### JWT Protection Strategy
- **Write Operations**: Protected (POST, PUT, DELETE)
- **Read Operations**: Public (GET endpoints under `/api/public/`)
- **Reasoning**: Portfolio data should be publicly viewable, but only the owner can modify it

## Error Responses
All endpoints return standardized error responses:
```json
{
  "error": "Error message",
  "message": "Detailed error description"
}
```

## Environment Variables Required
- `JWT_SECRET`: Secret key for JWT signing
- `ADMIN_PASS`: Admin password for authentication
- `MONGODB_URI`: MongoDB connection string
- `DB_NAME`: Database name
- `CORS_ALLOW_ORIGINS`: Comma-separated sites that may call the API. The owner's `.dev` sites are always allowed
- `REVIEW_KEY_SHA256` (optional): SHA-256 of the key the content sync client sends. Overrides the built-in digest

## Testing the API

1. **Get JWT Token**:
   ```bash
   curl -X POST http://localhost:5000/api/admin/auth \
   -H "Content-Type: application/json" \
   -d '{"email":"admin@example.com","password":"password","adminPass":"your_admin_pass"}'
   ```

2. **Create a Project**:
   ```bash
   curl -X POST http://localhost:5000/api/projects \
   -H "Content-Type: application/json" \
   -H "Authorization: Bearer <your_jwt_token>" \
   -d '{"project_name":"My Project","description":"Project description","skills":["Go","React"]}'
   ```

3. **Get All Projects** (Public):
   ```bash
   curl http://localhost:5000/api/public/projects
   ```
