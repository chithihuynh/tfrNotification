package activities

import (
	"context"

	"github.com/chithihuynh/tfrNotification/internal/telegram"
)

// Activites carries the dependencies every activity method needs. Making
// activites methods on a struct rather than free functions is how you inject
// clients without package-level globals
type Activities struct {
	Telegram telegram.Poster
}

type PostMessageInput struct {
	Text    string `json:"text"`
	ReplyTo int64  `json:"replay_to"`
}

type PostMessageOutput struct {
	MessageID int64 `json:"message_id"`
}

func (a *Activities) PostMessage(ctx context.Context, in PostMessageInput) (*PostMessageOutput, error) {
	id, err := a.Telegram.Send(ctx, telegram.SendRequest{
		Text:    in.Text,
		ReplyTo: in.ReplyTo,
	})
	if err != nil {
		return nil, err
	}

	return &PostMessageOutput{MessageID: id}, nil
}
