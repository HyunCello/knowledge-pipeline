package slack

// RawData is the on-disk format for cached Slack data.
type RawData struct {
	FetchedAt   string             `json:"fetched_at"`
	Channels    []Channel          `json:"channels"`
	Users       []User             `json:"users"`
	ChannelMsgs []ChannelMsgs      `json:"channel_msgs"`
	Files       []File             `json:"files"`
}

// ChannelMsgs holds messages for a single channel.
type ChannelMsgs struct {
	ChannelID   string    `json:"channel_id"`
	ChannelName string    `json:"channel_name"`
	Messages    []Message `json:"messages"`
}

// File represents a Slack file (image, document, etc.).
type File struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Title         string   `json:"title"`
	Mimetype      string   `json:"mimetype"`
	Filetype      string   `json:"filetype"`
	Size          int      `json:"size"`
	User          string   `json:"user"`
	Created       int64    `json:"created"`
	Channels      []string `json:"channels"`
	URLPrivate    string   `json:"url_private"`
	URLDownload   string   `json:"url_private_download"`
	Thumb360      string   `json:"thumb_360"`
	Thumb720      string   `json:"thumb_720"`
	AltText       string   `json:"alt_text"`      // AI-generated description
	MessageCtx    string   `json:"message_ctx"`   // Surrounding message text
	InitialComment string  `json:"initial_comment"` // First comment on file
}

// FileShare represents a file share entry from files.info shares field.
type FileShare struct {
	ChannelName string `json:"channel_name"`
	User        string `json:"user"`
	Text        string `json:"text"`
	TS          string `json:"ts"`
}
