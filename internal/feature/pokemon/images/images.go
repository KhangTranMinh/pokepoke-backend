// Package images caches Pokémon artwork on disk (docs/design.md §5.3): it
// downloads the official artwork, writes it with a 256 px thumbnail
// atomically, and records the result in pokemon.image_status.
package images

// Tải ảnh gốc về đĩa VPS và tạo thumbnail 256 px. Trên VPS, Go chỉ GHI ảnh; Caddy đọc file và trả cho app.

import (
	_ "embed" // placeholder.png
)

// Statuses stored in pokemon.image_status.
const (
	StatusPending = "pending"
	StatusCached  = "cached"
	StatusMissing = "missing"
)

// quizDir holds the quiz silhouettes. Their names are random, so a URL says
// nothing about the Pokémon.
const quizDir = "quiz"

// cardDir holds the card images of the rewards.
const cardDir = "cards"
