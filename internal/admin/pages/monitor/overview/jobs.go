package overview

import (
	"strings"
)

// jobHelp describes a background job by the name it registers in jobstatus.
func jobHelp(name string) string {
	switch name {
	case "catalog sync":
		return "Refreshes the Pokémon list from PokeAPI: at startup when due, then every 24 h; retries 5 min after a failure."
	case "detail warmup":
		return "Fetches Pokémon details that are still missing, after each sync or at startup. Single failures only appear in the log."
	case "image cache":
		return "Downloads pending artwork and makes thumbnails; checks again every minute, or 5 min after failures."
	case "reward images":
		return "Downloads card images of rewards that are missing on disk (after a restore), at startup and every 10 min."
	case "quiz silhouettes":
		return "Draws quiz silhouettes whose file is missing (e.g. after a restore): at startup, then every 10 minutes. An error usually means the artwork is not downloaded again yet."
	case "daily cleanup":
		return "Deletes expired sign-in sessions, installations silent for 90 days, events older than 90 days and chatbot answers older than 24 h: at startup, then every 24 h."
	}
	if topic, ok := strings.CutPrefix(name, "push "); ok {
		return "Sends a random Pokémon to the topic " + topic + " at every slot. An error means the latest handled slot failed."
	}
	return "Background task."
}
