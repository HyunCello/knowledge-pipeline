package slack

// RawData is the on-disk format for cached Slack data.
type RawData struct {
	FetchedAt   string             `json:"fetched_at"`
	Channels    []Channel          `json:"channels"`
	Users       []User             `json:"users"`
	ChannelMsgs []ChannelMsgs      `json:"channel_msgs"`
}

// ChannelMsgs holds messages for a single channel.
type ChannelMsgs struct {
	ChannelID   string    `json:"channel_id"`
	ChannelName string    `json:"channel_name"`
	Messages    []Message `json:"messages"`
}
