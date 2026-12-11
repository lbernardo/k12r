package audit

// Audit types of the notification channels (package notify).
const (
	TypeNotifyChannelCreate = "notify.channel_create"
	TypeNotifyChannelUpdate = "notify.channel_update"
	TypeNotifyChannelDelete = "notify.channel_delete"
	TypeNotifyTest          = "notify.test"
	TypeNotifyFailed        = "notify.failed"
)
