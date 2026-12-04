package modelnotice

import "time"

const (
	// Interval is how often the detection runs.
	Interval = 15 * time.Minute
	// ShortWait is how long additions, removals from a profile while the
	// gateway still lists the model, and removals of a marked model wait.
	ShortWait = 6 * time.Hour
	// LongWait is how long the removal of an unmarked model from the gateway
	// waits, in case the gateway only lost it briefly.
	LongWait = 72 * time.Hour
	// MarkGrace is how long after it is set a mark is announced.
	MarkGrace = time.Hour
	// MailGrouping holds a profile's mail while another of its pending
	// changes confirms within this time.
	MailGrouping = time.Hour
	// NoteDuration is how long the corner note lasts.
	NoteDuration = 72 * time.Hour
	// PopupWindow is how old a change can be and still be in the popup.
	PopupWindow = 30 * 24 * time.Hour
)
