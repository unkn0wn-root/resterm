package stream

// WSType names a WebSocket frame the way transcripts show it. It is the
// opcode's name, except that a text frame sent as JSON is "json".
type WSType string

const (
	WSText   WSType = "text"
	WSJSON   WSType = "json"
	WSBinary WSType = "binary"
	WSPing   WSType = "ping"
	WSPong   WSType = "pong"
	WSClose  WSType = "close"
)

// WSClosedBy names what ended a WebSocket session.
type WSClosedBy string

const (
	WSClosedByServer   WSClosedBy = "server"
	WSClosedByClient   WSClosedBy = "client"
	WSClosedByTimeout  WSClosedBy = "timeout"
	WSClosedByCanceled WSClosedBy = "canceled"
	WSClosedByError    WSClosedBy = "error"
)

// WSCloseCode is a close status code from RFC 6455 section 7.4.
type WSCloseCode int

const (
	WSCloseNormal         WSCloseCode = 1000
	WSCloseGoingAway      WSCloseCode = 1001
	WSCloseNoStatus       WSCloseCode = 1005
	WSCloseInvalidPayload WSCloseCode = 1007
)

// IsError reports whether a close code signals failure. Zero means no
// close frame arrived, and 1005 means the frame had no code.
func (c WSCloseCode) IsError() bool {
	switch c {
	case 0, WSCloseNormal, WSCloseGoingAway, WSCloseNoStatus:
		return false
	default:
		return true
	}
}

type WSMetadata struct {
	Type WSType
	// Step labels what sent the frame: a @ws step, the console, or a close
	// resterm sends itself.
	Step string
	// ClosedBy, Code and Reason describe how the session ended. Code is set
	// only on a close frame.
	ClosedBy WSClosedBy
	Code     WSCloseCode
	Reason   string
}

func (m WSMetadata) size() int {
	return len(m.Step) + len(m.Reason)
}
