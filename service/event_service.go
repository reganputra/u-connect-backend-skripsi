package service

import (
	"errors"
	"sync/atomic"
	"time"

	"github.com/reganputra/skripsi-backend/constant"
	"github.com/reganputra/skripsi-backend/models"
	"github.com/reganputra/skripsi-backend/repository"
	"github.com/reganputra/skripsi-backend/utils"
)

var validEventStatuses = constant.EventStatuses

// ─── DTOs ─────────────────────────────────────────────────────────────────────

type EventRequest struct {
	Title       string     `json:"title"`
	Organizer   *string    `json:"organizer"`
	Description *string    `json:"description"`
	PhotoURL    *string    `json:"photo_url"`
	Location    *string    `json:"location"`
	Capacity    *int       `json:"capacity"`
	StartTime   *time.Time `json:"start_time"`
	EndTime     *time.Time `json:"end_time"`
	Status      string     `json:"status"`
}

type EventAgendaRequest struct {
	Description string     `json:"description"`
	AgendaTime  *time.Time `json:"agenda_time"`
}

// ─── Interface ────────────────────────────────────────────────────────────────

type EventService interface {
	CreateEvent(userID uint, req EventRequest) (*models.Event, error)
	GetEvents(page, limit int) ([]models.Event, int64, error)
	GetMyOwnedEvents(userID uint, page, limit int) ([]models.Event, int64, error)
	GetMyRegisteredEvents(userID uint, page, limit int) ([]models.Event, int64, error)
	GetEventByID(id uint) (*models.Event, error)
	UpdateEvent(userID, eventID uint, req EventRequest) (*models.Event, error)
	DeleteEvent(userID, eventID uint) error
	RegisterForEvent(userID, eventID uint) error
	CancelRegistration(userID, eventID uint) error
	GetParticipants(eventID uint) ([]models.EventRegistration, error)
	AddAgenda(userID, eventID uint, req EventAgendaRequest) (*models.EventAgenda, error)
	UpdateAgenda(userID, agendaID uint, req EventAgendaRequest) (*models.EventAgenda, error)
	DeleteAgenda(userID, agendaID uint) error
}

// ─── Struct ───────────────────────────────────────────────────────────────────

const eventStatusSyncInterval = time.Minute

type eventService struct {
	eventRepo  repository.EventRepository
	agendaRepo repository.EventAgendaRepository
	regRepo    repository.EventRegistrationRepository
	userRepo   repository.UserRepository
	lastSyncNs atomic.Int64
}

func hydrateEventUsers(event *models.Event) {
	if event == nil {
		return
	}
	ApplyUserPicture(&event.User)
	for i := range event.Registrations {
		ApplyUserPicture(&event.Registrations[i].User)
	}
}

func hydrateParticipantUsers(regs []models.EventRegistration) {
	for i := range regs {
		ApplyUserPicture(&regs[i].User)
	}
}

func calculateEventSeatLeft(capacity *int, registeredCount int64) *int {
	if capacity == nil || *capacity <= 0 {
		return nil
	}

	left := *capacity - int(registeredCount)
	if left < 0 {
		left = 0
	}

	return &left
}

func (s *eventService) attachEventRegistrationStats(event *models.Event) error {
	count, err := s.eventRepo.CountEventRegistrations(event.ID)
	if err != nil {
		return err
	}

	event.AttendantCount = count
	event.SeatLeft = calculateEventSeatLeft(event.Capacity, count)
	return nil
}

func (s *eventService) attachEventsRegistrationStats(events []models.Event) error {
	if len(events) == 0 {
		return nil
	}

	// Collect event IDs and fetch all counts in one query (avoids N+1).
	eventIDs := make([]uint, 0, len(events))
	for i := range events {
		eventIDs = append(eventIDs, events[i].ID)
	}
	counts, err := s.eventRepo.CountEventRegistrationsBatch(eventIDs)
	if err != nil {
		return err
	}

	for i := range events {
		count := counts[events[i].ID] // zero if not in map (no registrations)
		events[i].AttendantCount = count
		events[i].SeatLeft = calculateEventSeatLeft(events[i].Capacity, count)
	}

	return nil
}

func (s *eventService) syncPastEventStatuses() error {
	now := time.Now().UnixNano()
	last := s.lastSyncNs.Load()
	if last != 0 && now-last < int64(eventStatusSyncInterval) {
		return nil
	}
	if !s.lastSyncNs.CompareAndSwap(last, now) {
		return nil
	}
	if _, err := s.eventRepo.AutoCompletePastEvents(time.Now()); err != nil {
		s.lastSyncNs.CompareAndSwap(now, last)
		return err
	}
	return nil
}

func NewEventService(
	eventRepo repository.EventRepository,
	agendaRepo repository.EventAgendaRepository,
	regRepo repository.EventRegistrationRepository,
	userRepo repository.UserRepository,
) EventService {
	return &eventService{
		eventRepo:  eventRepo,
		agendaRepo: agendaRepo,
		regRepo:    regRepo,
		userRepo:   userRepo,
	}
}

// ─── Event CRUD ───────────────────────────────────────────────────────────────

func (s *eventService) CreateEvent(userID uint, req EventRequest) (*models.Event, error) {
	if req.Title == "" {
		return nil, errors.New("judul wajib diisi")
	}
	status := req.Status
	if status == "" {
		status = constant.StatusUpcoming
	}
	if !validEventStatuses[status] {
		return nil, errors.New("status tidak valid: harus upcoming, ongoing, completed, atau cancelled")
	}
	if req.Capacity != nil && *req.Capacity < 0 {
		return nil, errors.New("kapasitas harus nol atau positif")
	}

	event := &models.Event{
		UserID:      userID,
		Title:       req.Title,
		Organizer:   req.Organizer,
		Description: req.Description,
		PhotoURL:    req.PhotoURL,
		Location:    req.Location,
		Capacity:    req.Capacity,
		StartTime:   req.StartTime,
		EndTime:     req.EndTime,
		Status:      status,
	}
	if err := s.eventRepo.CreateEvent(event); err != nil {
		return nil, errors.New("gagal membuat acara")
	}

	event.AttendantCount = 0
	event.SeatLeft = calculateEventSeatLeft(event.Capacity, 0)
	return event, nil
}

func (s *eventService) GetEvents(page, limit int) ([]models.Event, int64, error) {
	if err := s.syncPastEventStatuses(); err != nil {
		return nil, 0, errors.New("gagal memperbarui status acara")
	}
	page, limit = utils.NormalizePagination(page, limit)
	offset := (page - 1) * limit
	events, total, err := s.eventRepo.FindEvents(offset, limit)
	if err != nil {
		return nil, 0, err
	}

	if err := s.attachEventsRegistrationStats(events); err != nil {
		return nil, 0, errors.New("gagal menghitung peserta acara")
	}

	return events, total, nil
}

func (s *eventService) GetMyOwnedEvents(userID uint, page, limit int) ([]models.Event, int64, error) {
	if err := s.syncPastEventStatuses(); err != nil {
		return nil, 0, errors.New("gagal memperbarui status acara")
	}
	page, limit = utils.NormalizePagination(page, limit)

	offset := (page - 1) * limit
	events, total, err := s.eventRepo.FindEventsByOwner(userID, offset, limit)
	if err != nil {
		return nil, 0, err
	}

	if err := s.attachEventsRegistrationStats(events); err != nil {
		return nil, 0, errors.New("gagal menghitung peserta acara")
	}

	return events, total, nil
}

func (s *eventService) GetMyRegisteredEvents(userID uint, page, limit int) ([]models.Event, int64, error) {
	if err := s.syncPastEventStatuses(); err != nil {
		return nil, 0, errors.New("gagal memperbarui status acara")
	}
	page, limit = utils.NormalizePagination(page, limit)

	offset := (page - 1) * limit
	events, total, err := s.regRepo.FindRegisteredEventsByUser(userID, offset, limit)
	if err != nil {
		return nil, 0, err
	}

	if err := s.attachEventsRegistrationStats(events); err != nil {
		return nil, 0, errors.New("gagal menghitung peserta acara")
	}

	return events, total, nil
}

func (s *eventService) GetEventByID(id uint) (*models.Event, error) {
	if err := s.syncPastEventStatuses(); err != nil {
		return nil, errors.New("gagal memperbarui status acara")
	}
	event, err := s.eventRepo.FindEventByID(id)
	if err != nil {
		return nil, NotFoundError("acara tidak ditemukan")
	}

	if err := s.attachEventRegistrationStats(event); err != nil {
		return nil, errors.New("gagal menghitung peserta acara")
	}
	hydrateEventUsers(event)

	return event, nil
}

func (s *eventService) UpdateEvent(userID, eventID uint, req EventRequest) (*models.Event, error) {
	event, err := s.eventRepo.FindEventByID(eventID)
	if err != nil {
		return nil, NotFoundError("acara tidak ditemukan")
	}
	if !IsOwnerOrAdmin(s.userRepo, userID, event.UserID) {
		return nil, ErrForbidden
	}

	if req.Title != "" {
		event.Title = req.Title
	}
	if req.Description != nil {
		event.Description = req.Description
	}
	if req.Organizer != nil {
		event.Organizer = req.Organizer
	}
	if req.PhotoURL != nil {
		event.PhotoURL = req.PhotoURL
	}
	if req.Location != nil {
		event.Location = req.Location
	}
	if req.Capacity != nil {
		if *req.Capacity < 0 {
			return nil, errors.New("kapasitas harus nol atau positif")
		}
		event.Capacity = req.Capacity
	}
	if req.StartTime != nil {
		event.StartTime = req.StartTime
	}
	if req.EndTime != nil {
		event.EndTime = req.EndTime
	}
	if req.Status != "" {
		if !validEventStatuses[req.Status] {
			return nil, errors.New("status tidak valid: harus upcoming, ongoing, completed, atau cancelled")
		}
		event.Status = req.Status
	}

	if err := s.eventRepo.UpdateEvent(event); err != nil {
		return nil, errors.New("gagal memperbarui acara")
	}

	if err := s.attachEventRegistrationStats(event); err != nil {
		return nil, errors.New("gagal menghitung peserta acara")
	}

	return event, nil
}

func (s *eventService) DeleteEvent(userID, eventID uint) error {
	event, err := s.eventRepo.FindEventByID(eventID)
	if err != nil {
		return NotFoundError("acara tidak ditemukan")
	}
	if !IsOwnerOrAdmin(s.userRepo, userID, event.UserID) {
		return ErrForbidden
	}
	return s.eventRepo.DeleteEvent(eventID)
}

// ─── Registration ─────────────────────────────────────────────────────────────

func (s *eventService) RegisterForEvent(userID, eventID uint) error {
	if err := s.syncPastEventStatuses(); err != nil {
		return errors.New("gagal memperbarui status acara")
	}
	event, err := s.eventRepo.FindEventByID(eventID)
	if err != nil {
		return NotFoundError("acara tidak ditemukan")
	}

	if event.Status == constant.StatusCompleted || event.Status == constant.StatusCancelled {
		return errors.New("pendaftaran tidak diperbolehkan untuk acara yang telah selesai atau dibatalkan")
	}

	existing, _ := s.regRepo.FindEventRegistration(eventID, userID)
	if existing != nil {
		return repository.ErrAlreadyRegistered
	}

	if event.Capacity != nil && *event.Capacity > 0 {
		count, err := s.eventRepo.CountEventRegistrations(eventID)
		if err != nil {
			return errors.New("gagal memeriksa kapasitas")
		}
		if count >= int64(*event.Capacity) {
			return errors.New("acara sudah mencapai kapasitas penuh")
		}
	}

	reg := &models.EventRegistration{
		EventID: eventID,
		UserID:  userID,
	}
	if err := s.regRepo.CreateEventRegistration(reg); err != nil {
		return err // passes ErrAlreadyRegistered through for 409 at controller
	}
	return nil
}

func (s *eventService) CancelRegistration(userID, eventID uint) error {
	_, err := s.eventRepo.FindEventByID(eventID)
	if err != nil {
		return NotFoundError("acara tidak ditemukan")
	}

	existing, err := s.regRepo.FindEventRegistration(eventID, userID)
	if err != nil || existing == nil {
		return errors.New("Anda belum terdaftar untuk acara ini")
	}

	return s.regRepo.DeleteEventRegistration(eventID, userID)
}

func (s *eventService) GetParticipants(eventID uint) ([]models.EventRegistration, error) {
	_, err := s.eventRepo.FindEventByID(eventID)
	if err != nil {
		return nil, NotFoundError("acara tidak ditemukan")
	}
	regs, err := s.regRepo.FindEventParticipants(eventID)
	if err != nil {
		return nil, err
	}
	hydrateParticipantUsers(regs)
	return regs, nil
}

// ─── Agenda ───────────────────────────────────────────────────────────────────

func (s *eventService) AddAgenda(userID, eventID uint, req EventAgendaRequest) (*models.EventAgenda, error) {
	if req.Description == "" {
		return nil, errors.New("deskripsi wajib diisi")
	}

	event, err := s.eventRepo.FindEventByID(eventID)
	if err != nil {
		return nil, NotFoundError("acara tidak ditemukan")
	}
	if !IsOwnerOrAdmin(s.userRepo, userID, event.UserID) {
		return nil, ErrForbidden
	}

	agenda := &models.EventAgenda{
		EventID:     eventID,
		Description: req.Description,
		AgendaTime:  req.AgendaTime,
	}
	if err := s.agendaRepo.CreateEventAgenda(agenda); err != nil {
		return nil, errors.New("gagal menambahkan agenda")
	}
	return agenda, nil
}

func (s *eventService) UpdateAgenda(userID, agendaID uint, req EventAgendaRequest) (*models.EventAgenda, error) {
	agenda, err := s.agendaRepo.FindEventAgendaByID(agendaID)
	if err != nil {
		return nil, NotFoundError("item agenda tidak ditemukan")
	}

	event, err := s.eventRepo.FindEventByID(agenda.EventID)
	if err != nil {
		return nil, NotFoundError("acara tidak ditemukan")
	}
	if !IsOwnerOrAdmin(s.userRepo, userID, event.UserID) {
		return nil, ErrForbidden
	}

	if req.Description != "" {
		agenda.Description = req.Description
	}
	if req.AgendaTime != nil {
		agenda.AgendaTime = req.AgendaTime
	}

	if err := s.agendaRepo.UpdateEventAgenda(agenda); err != nil {
		return nil, errors.New("gagal memperbarui agenda")
	}
	return agenda, nil
}

func (s *eventService) DeleteAgenda(userID, agendaID uint) error {
	agenda, err := s.agendaRepo.FindEventAgendaByID(agendaID)
	if err != nil {
		return NotFoundError("item agenda tidak ditemukan")
	}

	event, err := s.eventRepo.FindEventByID(agenda.EventID)
	if err != nil {
		return NotFoundError("acara tidak ditemukan")
	}
	if !IsOwnerOrAdmin(s.userRepo, userID, event.UserID) {
		return ErrForbidden
	}

	return s.agendaRepo.DeleteEventAgenda(agendaID)
}
