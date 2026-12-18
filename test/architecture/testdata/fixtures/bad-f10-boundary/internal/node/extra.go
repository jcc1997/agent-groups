package node

func dialAgain() error {
	return websocket.Dial("ws://127.0.0.1:4517/api/v1/nodes/ws")
}
