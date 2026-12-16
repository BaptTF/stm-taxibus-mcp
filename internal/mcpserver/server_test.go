package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/BaptTF/stm-taxibus-mcp/internal/config"
	"github.com/BaptTF/stm-taxibus-mcp/internal/stm"
)

type stubClient struct {
	now          time.Time
	lastBookReq  stm.BookRequest
	morningForm  *stm.BookingForm
	eveningForm  *stm.BookingForm
	reservations []stm.Reservation
}

func (s *stubClient) Now() time.Time { return s.now }

func (s *stubClient) GetBookingForm(_ context.Context, route config.Route) (*stm.BookingForm, error) {
	if route.LID == "101" {
		return s.morningForm, nil
	}
	return s.eveningForm, nil
}

func (s *stubClient) ListReservations(_ context.Context) ([]stm.Reservation, error) {
	return s.reservations, nil
}

func (s *stubClient) Book(_ context.Context, req stm.BookRequest) (*stm.BookResult, error) {
	s.lastBookReq = req
	res := stm.Reservation{
		ID:          "20261230-999999-1-A",
		Status:      "upcoming",
		Date:        req.Date,
		Time:        req.Time,
		Departure:   "#" + req.Route.ADP,
		Destination: "#" + req.Route.ADS,
		ADP:         req.Route.ADP,
		ADS:         req.Route.ADS,
		LID:         req.Route.LID,
		Cancellable: true,
	}
	return &stm.BookResult{
		Departure:         res.Departure,
		Destination:       res.Destination,
		Date:              req.Date,
		Time:              req.Time,
		Reservation:       &res,
		EmailConfirmation: req.SendEmail,
	}, nil
}

func (s *stubClient) CancelReservation(_ context.Context, id string) (*stm.Reservation, error) {
	return &stm.Reservation{ID: id, Status: "cancelled"}, nil
}

func (s *stubClient) Reschedule(_ context.Context, id, newDate, newTime, dir string, sendEmail bool) (*stm.RescheduleResult, error) {
	return &stm.RescheduleResult{
		Direction:            dir,
		CancelledReservation: &stm.Reservation{ID: id, Status: "cancelled"},
		NewBooking:           &stm.BookResult{Date: newDate, Time: newTime, EmailConfirmation: sendEmail},
	}, nil
}

func (s *stubClient) TrackTaxi(_ context.Context) (*stm.TrackStatus, error) {
	return &stm.TrackStatus{Message: "Aucun trajet actif", Refreshing: false}, nil
}

func TestStreamableHTTPServerEndToEnd(t *testing.T) {
	loc, _ := time.LoadLocation("America/Toronto")
	cfg := &config.Config{
		Email:             "rider@example.com",
		Password:          "pass",
		BaseURL:           "https://taxicollectif.stm.info",
		Timezone:          "America/Toronto",
		Location:          loc,
		MorningCutoff:     "12:00",
		MorningCutoffMins: 720,
		Morning:           config.Route{ADP: "10001", ADS: "10002", LID: "101", Label: "Station -> Office"},
		Evening:           config.Route{ADP: "10002", ADS: "10001", LID: "102", Label: "Office -> Station"},
	}

	stub := &stubClient{
		now: time.Date(2026, 12, 30, 8, 0, 0, 0, loc),
		morningForm: &stm.BookingForm{
			DepartureLabel:   "Arrêt #10001 - Station",
			DestinationLabel: "Arrêt #10002 - Office",
			Days: []stm.DaySchedule{{
				Index: 0, Date: "2026-12-30", DateLabel: "Mercredi 30 décembre",
				OutboundSlots: []stm.Slot{{ID: "1", Time: "08:55"}, {ID: "2", Time: "17:15"}},
			}},
		},
		eveningForm: &stm.BookingForm{
			DepartureLabel:   "Arrêt #10002 - Office",
			DestinationLabel: "Arrêt #10001 - Station",
			Days: []stm.DaySchedule{{
				Index: 0, Date: "2026-12-30", DateLabel: "Mercredi 30 décembre",
				OutboundSlots: []stm.Slot{{ID: "3", Time: "08:55"}, {ID: "4", Time: "17:15"}},
			}},
		},
		reservations: []stm.Reservation{
			{ID: "20261230-999999-1-A", Status: "upcoming", Date: "2026-12-30", Time: "08:55", Cancellable: true},
			{ID: "20261229-999999-2-A", Status: "completed", Date: "2026-12-29", Time: "17:15"},
		},
	}

	srv := New(cfg, stub)
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, &mcp.StreamableHTTPOptions{
		Stateless: true,
	})
	ts := httptest.NewServer(handler)
	defer ts.Close()

	ctx := context.Background()
	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	session, err := mcpClient.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: ts.URL}, nil)
	if err != nil {
		t.Fatalf("connect streamable HTTP client: %v", err)
	}
	defer session.Close()

	toolsRes, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	if len(toolsRes.Tools) != 6 {
		t.Fatalf("got %d tools, want 6", len(toolsRes.Tools))
	}

	// Morning booking automatically chooses morning route (LID 101).
	callRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "book_taxi",
		Arguments: map[string]any{"time": "08:55", "date": "today"},
	})
	if err != nil {
		t.Fatalf("CallTool book_taxi morning: %v", err)
	}
	if callRes.IsError {
		t.Fatalf("book_taxi morning returned tool error: %+v", callRes.Content)
	}
	if stub.lastBookReq.Route.LID != "101" {
		t.Errorf("morning book used LID=%s, want 101", stub.lastBookReq.Route.LID)
	}

	// Evening booking automatically chooses opposite evening route (LID 102).
	callRes, err = session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "book_taxi",
		Arguments: map[string]any{"time": "17:15", "date": "today"},
	})
	if err != nil {
		t.Fatalf("CallTool book_taxi evening: %v", err)
	}
	if callRes.IsError {
		t.Fatalf("book_taxi evening returned tool error: %+v", callRes.Content)
	}
	if stub.lastBookReq.Route.LID != "102" {
		t.Errorf("evening book used LID=%s, want 102", stub.lastBookReq.Route.LID)
	}

	// list_available_slots auto mode filters morning <12:00 and evening >=12:00.
	slotsRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "list_available_slots",
		Arguments: map[string]any{"date": "today"},
	})
	if err != nil {
		t.Fatalf("CallTool list_available_slots: %v", err)
	}
	rawJSON, err := json.Marshal(slotsRes.StructuredContent)
	if err != nil {
		t.Fatalf("marshal structured content: %v", err)
	}
	var parsed ListSlotsOutput
	if err := json.Unmarshal(rawJSON, &parsed); err != nil {
		t.Fatalf("unmarshal ListSlotsOutput: %v", err)
	}
	if len(parsed.Routes) != 2 {
		t.Fatalf("expected 2 routes in auto mode, got %d", len(parsed.Routes))
	}
	if len(parsed.Routes[0].Days[0].Times) != 1 || parsed.Routes[0].Days[0].Times[0] != "08:55" {
		t.Errorf("unexpected morning filtered slots: %+v", parsed.Routes[0].Days[0].Times)
	}
	if len(parsed.Routes[1].Days[0].Times) != 1 || parsed.Routes[1].Days[0].Times[0] != "17:15" {
		t.Errorf("unexpected evening filtered slots: %+v", parsed.Routes[1].Days[0].Times)
	}
}
