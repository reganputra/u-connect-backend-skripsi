package service

import (
	"errors"
	"testing"

	"github.com/reganputra/skripsi-backend/models"
	"github.com/reganputra/skripsi-backend/repository"
)

type stubMsgFollowRepo struct {
	repository.FollowRepository
	connected bool
}

func (r *stubMsgFollowRepo) AreConnected(uint, uint) (bool, error) { return r.connected, nil }

type stubMessageRepo struct {
	repository.MessageRepository
	messages map[uint]*models.Message
	created  *models.Message
}

func (r *stubMessageRepo) FindByID(id uint) (*models.Message, error) {
	if m, ok := r.messages[id]; ok {
		return m, nil
	}
	return nil, errors.New("not found")
}

func (r *stubMessageRepo) Create(m *models.Message) error {
	m.ID = 100
	r.created = m
	return nil
}

func TestMessageService_SendMessage(t *testing.T) {
	t.Parallel()

	replyOwn := uint(10)
	replyOtherConv := uint(20)
	replyMissing := uint(99)

	existingMsgs := map[uint]*models.Message{
		10: {SenderID: 2, ReceiverID: 1, Content: "hi"},
		20: {SenderID: 3, ReceiverID: 4, Content: "private"},
	}

	tests := []struct {
		name       string
		senderID   uint
		receiverID uint
		content    string
		replyToID  *uint
		connected  bool
		wantErr    bool
	}{
		{"self message rejected", 1, 1, "hello", nil, true, true},
		{"empty content rejected", 1, 2, "", nil, true, true},
		{"not following rejected", 1, 2, "hello", nil, false, true},
		{"missing reply target rejected", 1, 2, "hello", &replyMissing, true, true},
		{"cross-conversation reply rejected", 1, 2, "hello", &replyOtherConv, true, true},
		{"valid message succeeds", 1, 2, "hello", nil, true, false},
		{"valid reply in same conversation succeeds", 1, 2, "replying", &replyOwn, true, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			msgRepo := &stubMessageRepo{messages: existingMsgs}
			svc := NewMessageService(msgRepo, &stubMsgFollowRepo{connected: tt.connected})

			got, err := svc.SendMessage(tt.senderID, tt.receiverID, tt.content, tt.replyToID)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error, got msg=%+v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got == nil || got.Content != tt.content {
				t.Fatalf("unexpected message: %+v", got)
			}
		})
	}
}
