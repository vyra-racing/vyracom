// Package livekit wraps the LiveKit administration API used by the control plane.
package livekit

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/livekit/protocol/auth"
	lk "github.com/livekit/protocol/livekit"
	"github.com/livekit/protocol/webhook"
	lksdk "github.com/livekit/server-sdk-go/v2"
	"github.com/twitchtv/twirp"
)

const (
	tokenTTL     = 3 * time.Minute
	emptyTimeout = 10 * 60 // seconds
	maxRoomSize  = 100     // hard ceiling, PostgreSQL enforces the per-room limit
)

type Client struct {
	rooms       *lksdk.RoomServiceClient
	key, secret string
}

type Participant struct {
	Identity   string
	CanPublish bool
}

func New(url, key, secret string) *Client {
	return &Client{
		rooms: lksdk.NewRoomServiceClient(url, key, secret),
		key:   key, secret: secret,
	}
}

func ignoreNotFound(err error) error {
	var te twirp.Error
	if errors.As(err, &te) && te.Code() == twirp.NotFound {
		return nil
	}
	return err
}

// EnsureRoom creates the media room, or keeps the existing one.
func (c *Client) EnsureRoom(ctx context.Context, room string) error {
	_, err := c.rooms.CreateRoom(ctx, &lk.CreateRoomRequest{Name: room, EmptyTimeout: emptyTimeout, MaxParticipants: maxRoomSize})
	return err
}

func (c *Client) DeleteRoom(ctx context.Context, room string) error {
	_, err := c.rooms.DeleteRoom(ctx, &lk.DeleteRoomRequest{Room: room})
	return ignoreNotFound(err)
}

func (c *Client) SetRoomMetadata(ctx context.Context, room, metadata string) error {
	_, err := c.rooms.UpdateRoomMetadata(ctx, &lk.UpdateRoomMetadataRequest{Room: room, Metadata: metadata})
	return ignoreNotFound(err)
}

func (c *Client) Participants(ctx context.Context, room string) ([]Participant, error) {
	res, err := c.rooms.ListParticipants(ctx, &lk.ListParticipantsRequest{Room: room})
	if err != nil {
		return nil, ignoreNotFound(err)
	}
	var out []Participant
	for _, p := range res.Participants {
		if p.State != lk.ParticipantInfo_DISCONNECTED {
			out = append(out, Participant{p.Identity, p.Permission.GetCanPublish()})
		}
	}
	return out, nil
}

func (c *Client) SetCanPublish(ctx context.Context, room, identity string, allowed bool) error {
	info, err := c.rooms.UpdateParticipant(ctx, &lk.UpdateParticipantRequest{
		Room: room, Identity: identity,
		Permission: &lk.ParticipantPermission{
			CanSubscribe:      true,
			CanPublish:        allowed,
			CanPublishSources: []lk.TrackSource{lk.TrackSource_MICROPHONE},
		},
	})
	if err != nil {
		return ignoreNotFound(err)
	}
	if info.Permission.GetCanPublish() != allowed {
		return fmt.Errorf("livekit did not apply the publish permission")
	}
	return nil
}

// RemoveParticipant disconnects the participant and invalidates admission tokens already issued to them.
func (c *Client) RemoveParticipant(ctx context.Context, room, identity string) error {
	_, err := c.rooms.RemoveParticipant(ctx, &lk.RoomParticipantIdentity{Room: room, Identity: identity})
	return ignoreNotFound(err)
}

func (c *Client) Token(room, identity, name string, canPublish bool) (string, error) {
	yes, no := true, false
	grant := &auth.VideoGrant{
		RoomJoin: true, Room: room,
		CanSubscribe: &yes, CanPublish: &canPublish, CanPublishData: &no,
	}
	grant.SetCanPublishSources([]lk.TrackSource{lk.TrackSource_MICROPHONE})
	return auth.NewAccessToken(c.key, c.secret).
		SetIdentity(identity).SetName(name).SetValidFor(tokenTTL).
		SetVideoGrant(grant).ToJWT()
}

// WebhookRoom verifies the webhook signature and returns the media room it concerns, if any.
func (c *Client) WebhookRoom(r *http.Request) (string, error) {
	event, err := webhook.ReceiveWebhookEvent(r, auth.NewSimpleKeyProvider(c.key, c.secret))
	if err != nil {
		return "", err
	}
	return event.GetRoom().GetName(), nil
}
