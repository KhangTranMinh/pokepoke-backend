package pokemon

// Một Pokémon trong danh sách: dựng từ dòng trong DB, kèm URL ảnh.

import (
	"encoding/json"
	"fmt"

	"github.com/KhangTranMinh/pokepoke-backend/internal/platform/db"
)

// Image statuses stored in pokemon.image_status.
const imageCached = "cached"

// Item is one entry of the list response (api.md §3.1).
type Item struct {
	ID           int64    `json:"id"`
	Name         string   `json:"name"`
	ImageURL     string   `json:"imageUrl"`
	ThumbnailURL string   `json:"thumbnailUrl"`
	Types        []string `json:"types"`
}

func (s *Service) item(r db.ListedPokemon) Item {
	img, thumb := s.imageURLs(r)
	return Item{ID: r.ID, Name: r.Name, ImageURL: img, ThumbnailURL: thumb, Types: parseTypes(r.Types)}
}

// ItemOf builds the list-style item (with image URLs) of a catalog row, for
// other features that show Pokémon (favourites).
func (s *Service) ItemOf(r db.ListedPokemon) Item { return s.item(r) }

// imageURLs always point at this server (design.md §5.3): the cached files, or
// the placeholder while the image is pending / missing. Never empty.
func (s *Service) imageURLs(r db.ListedPokemon) (image, thumb string) {
	return ImageURLs(s.imageBaseURL, r.ID, r.ImageStatus)
}

// ImageURLs builds the image and thumbnail URLs of a Pokémon from
// PUBLIC_IMAGE_BASE_URL (no trailing slash) and its image_status; the push job
// reuses it so notifications carry the same thumbnail as the list endpoint.
//
// Server không trả null cho ảnh: chưa tải xong thì trả ảnh placeholder. Tải xong, URL đổi sang ảnh thật,
// nên thư viện ảnh trong app (Coil / Glide) tự coi là ảnh mới và không dính cache cũ.
func ImageURLs(baseURL string, id int64, imageStatus string) (image, thumb string) {
	if imageStatus == imageCached {
		return fmt.Sprintf("%s/artwork/%d.png", baseURL, id), fmt.Sprintf("%s/thumb/%d.png", baseURL, id)
	}
	p := baseURL + "/placeholder.png"
	return p, p
}

// parseTypes decodes pokemon.types; anything malformed degrades to [] so the
// JSON field is always an array.
func parseTypes(raw string) []string {
	types := []string{}
	if err := json.Unmarshal([]byte(raw), &types); err != nil || types == nil {
		return []string{}
	}
	return types
}
