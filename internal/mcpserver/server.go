package mcpserver

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/BaptTF/stm-taxibus-mcp/internal/config"
	"github.com/BaptTF/stm-taxibus-mcp/internal/stm"
)

const (
	ServerName    = "stm-taxibus-mcp"
	ServerVersion = "0.1.0"
)

// Client defines the STM Taxibus operations required by the MCP server.
type Client interface {
	Now() time.Time
	GetBookingForm(ctx context.Context, route config.Route) (*stm.BookingForm, error)
	ListReservations(ctx context.Context) ([]stm.Reservation, error)
	Book(ctx context.Context, req stm.BookRequest) (*stm.BookResult, error)
	CancelReservation(ctx context.Context, reservationID string) (*stm.Reservation, error)
	Reschedule(ctx context.Context, reservationID, newDate, newTime, direction string, sendEmail bool) (*stm.RescheduleResult, error)
	TrackTaxi(ctx context.Context) (*stm.TrackStatus, error)
}

type ListSlotsInput struct {
	Date      string `json:"date,omitempty" jsonschema:"Date to check: 'today', 'tomorrow', or 'YYYY-MM-DD'. Omit to return all bookable days (next 7 days)."`
	Direction string `json:"direction,omitempty" jsonschema:"Route direction: 'auto' (default, returns morning slots before cutoff and evening/reverse slots at or after cutoff), 'morning', or 'evening'."`
}

type DirectionSlots struct {
	Direction   string        `json:"direction"`
	Departure   string        `json:"departure"`
	Destination string        `json:"destination"`
	Days        []DaySlotView `json:"days"`
}

type DaySlotView struct {
	Date      string   `json:"date"`
	DateLabel string   `json:"date_label"`
	Times     []string `json:"times"`
}

type ListSlotsOutput struct {
	Timezone      string           `json:"timezone"`
	Now           string           `json:"now"`
	MorningCutoff string           `json:"morning_cutoff"`
	Routes        []DirectionSlots `json:"routes"`
}

type BookTaxiInput struct {
	Time       string `json:"time" jsonschema:"Departure time in 24-hour HH:MM format (e.g. '08:55' or '17:15')."`
	Date       string `json:"date,omitempty" jsonschema:"Trip date: 'today' (default), 'tomorrow', or 'YYYY-MM-DD'."`
	Direction  string `json:"direction,omitempty" jsonschema:"Direction: 'auto' (default, uses morning route before cutoff and reverse evening route at/after cutoff), 'morning', or 'evening'."`
	ReturnTime string `json:"return_time,omitempty" jsonschema:"Optional same-day return departure time in HH:MM format (reverse direction, at least 59 minutes after outbound departure)."`
	SendEmail  *bool  `json:"send_email,omitempty" jsonschema:"Whether STM should send an email confirmation (default true)."`
}

type BookTaxiOutput struct {
	Direction string          `json:"direction"`
	Booking   *stm.BookResult `json:"booking"`
}

type ListReservationsInput struct {
	Status string `json:"status,omitempty" jsonschema:"Filter reservations by status: 'upcoming' (default), 'all', 'completed', or 'cancelled'."`
}

type ListReservationsOutput struct {
	Timezone     string            `json:"timezone"`
	Count        int               `json:"count"`
	Reservations []stm.Reservation `json:"reservations"`
}

type CancelReservationInput struct {
	ReservationID string `json:"reservation_id" jsonschema:"Reservation ID (RID) from list_reservations, e.g. '20261230-999999-1-A'."`
}

type CancelReservationOutput struct {
	Cancelled *stm.Reservation `json:"cancelled"`
}

type RescheduleTaxiInput struct {
	ReservationID string `json:"reservation_id" jsonschema:"Upcoming reservation ID (RID) to replace."`
	NewTime       string `json:"new_time" jsonschema:"New departure time in 24-hour HH:MM format (e.g. '08:45' or '17:25')."`
	NewDate       string `json:"new_date,omitempty" jsonschema:"New date ('today', 'tomorrow', or 'YYYY-MM-DD'). Defaults to the existing reservation's date."`
	Direction     string `json:"direction,omitempty" jsonschema:"Direction for the new booking: 'auto' (default, picks morning/evening from new_time), 'morning', 'evening', or 'keep' (preserve existing route)."`
	SendEmail     *bool  `json:"send_email,omitempty" jsonschema:"Whether STM should send an email confirmation (default true)."`
}

type TrackTaxiInput struct{}

// New creates and configures the MCP server with all STM Taxibus tools.
func New(cfg *config.Config, client Client) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{
		Name:    ServerName,
		Version: ServerVersion,
	}, &mcp.ServerOptions{
		Instructions: fmt.Sprintf(
			"Automates STM Taxibus (taxicollectif.stm.info) bookings in timezone %s. "+
				"By default (direction='auto'), departures before %s use the morning route (%s) "+
				"and departures at or after %s use the reverse evening route (%s). "+
				"STM requires booking at least 30 minutes before departure.",
			cfg.Timezone, cfg.MorningCutoff, cfg.Morning.Label, cfg.MorningCutoff, cfg.Evening.Label,
		),
	})

	boolPtr := func(v bool) *bool { return &v }

	mcp.AddTool(s, &mcp.Tool{
		Name: "list_available_slots",
		Description: fmt.Sprintf(
			"List available STM Taxibus departure times. With direction='auto' (default), returns morning route slots before %s and evening/reverse route slots at or after %s.",
			cfg.MorningCutoff, cfg.MorningCutoff,
		),
		Annotations: &mcp.ToolAnnotations{
			Title:          "List available Taxibus slots",
			ReadOnlyHint:   true,
			IdempotentHint: true,
			OpenWorldHint:  boolPtr(true),
		},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in ListSlotsInput) (*mcp.CallToolResult, ListSlotsOutput, error) {
		out, err := handleListSlots(ctx, cfg, client, in)
		if err != nil {
			return nil, ListSlotsOutput{}, err
		}
		return nil, out, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name: "book_taxi",
		Description: fmt.Sprintf(
			"Book an STM Taxibus trip. When direction is 'auto' (default), times before %s book the morning direction (%s) and times at or after %s book the opposite evening direction (%s). Optionally provide return_time to book the return trip in the same request.",
			cfg.MorningCutoff, cfg.Morning.Label, cfg.MorningCutoff, cfg.Evening.Label,
		),
		Annotations: &mcp.ToolAnnotations{
			Title:           "Book an STM Taxibus trip",
			ReadOnlyHint:    false,
			DestructiveHint: boolPtr(false),
			IdempotentHint:  false,
			OpenWorldHint:   boolPtr(true),
		},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in BookTaxiInput) (*mcp.CallToolResult, BookTaxiOutput, error) {
		out, err := handleBookTaxi(ctx, cfg, client, in)
		if err != nil {
			return nil, BookTaxiOutput{}, err
		}
		return nil, out, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "list_reservations",
		Description: "List STM Taxibus reservations (defaults to upcoming reservations; can also filter by 'all', 'completed', or 'cancelled').",
		Annotations: &mcp.ToolAnnotations{
			Title:          "List Taxibus reservations",
			ReadOnlyHint:   true,
			IdempotentHint: true,
			OpenWorldHint:  boolPtr(true),
		},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in ListReservationsInput) (*mcp.CallToolResult, ListReservationsOutput, error) {
		out, err := handleListReservations(ctx, cfg, client, in)
		if err != nil {
			return nil, ListReservationsOutput{}, err
		}
		return nil, out, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "cancel_reservation",
		Description: "Cancel an upcoming STM Taxibus reservation by its reservation_id (RID).",
		Annotations: &mcp.ToolAnnotations{
			Title:           "Cancel a Taxibus reservation",
			ReadOnlyHint:    false,
			DestructiveHint: boolPtr(true),
			IdempotentHint:  false,
			OpenWorldHint:   boolPtr(true),
		},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in CancelReservationInput) (*mcp.CallToolResult, CancelReservationOutput, error) {
		res, err := client.CancelReservation(ctx, in.ReservationID)
		if err != nil {
			return nil, CancelReservationOutput{}, err
		}
		return nil, CancelReservationOutput{Cancelled: res}, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "reschedule_taxi",
		Description: "Change the time (and optionally date or direction) of an existing upcoming STM Taxibus reservation. Validates and books the new time BEFORE cancelling the old reservation so you are never left without a ride.",
		Annotations: &mcp.ToolAnnotations{
			Title:           "Reschedule a Taxibus reservation",
			ReadOnlyHint:    false,
			DestructiveHint: boolPtr(true),
			IdempotentHint:  false,
			OpenWorldHint:   boolPtr(true),
		},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in RescheduleTaxiInput) (*mcp.CallToolResult, *stm.RescheduleResult, error) {
		out, err := handleRescheduleTaxi(ctx, client, in)
		if err != nil {
			return nil, nil, err
		}
		return nil, out, nil
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "track_taxi",
		Description: "Check live tracking status / GPS position of your assigned STM Taxibus vehicle ('Suivre mon véhicule').",
		Annotations: &mcp.ToolAnnotations{
			Title:          "Track assigned Taxibus vehicle",
			ReadOnlyHint:   true,
			IdempotentHint: true,
			OpenWorldHint:  boolPtr(true),
		},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ TrackTaxiInput) (*mcp.CallToolResult, *stm.TrackStatus, error) {
		status, err := client.TrackTaxi(ctx)
		if err != nil {
			return nil, nil, err
		}
		return nil, status, nil
	})

	return s
}

func handleListSlots(ctx context.Context, cfg *config.Config, client Client, in ListSlotsInput) (ListSlotsOutput, error) {
	now := client.Now()
	var filterDate string
	if strings.TrimSpace(in.Date) != "" {
		var err error
		filterDate, err = resolveDate(in.Date, now)
		if err != nil {
			return ListSlotsOutput{}, err
		}
	}

	dir := strings.ToLower(strings.TrimSpace(in.Direction))
	if dir == "" {
		dir = "auto"
	}

	out := ListSlotsOutput{
		Timezone:      cfg.Timezone,
		Now:           now.Format("2006-01-02 15:04"),
		MorningCutoff: cfg.MorningCutoff,
	}

	loadDir := func(name string, route config.Route, filter func(mins int) bool) (DirectionSlots, error) {
		form, err := client.GetBookingForm(ctx, route)
		if err != nil {
			return DirectionSlots{}, fmt.Errorf("load %s schedule: %w", name, err)
		}
		ds := DirectionSlots{
			Direction:   name,
			Departure:   nonEmpty(form.DepartureLabel, "#"+route.ADP),
			Destination: nonEmpty(form.DestinationLabel, "#"+route.ADS),
		}
		for _, day := range form.Days {
			if filterDate != "" && day.Date != filterDate {
				continue
			}
			times := make([]string, 0, len(day.OutboundSlots))
			for _, slot := range day.OutboundSlots {
				if filter != nil {
					mins, _, err := config.ParseHHMM(slot.Time)
					if err == nil && !filter(mins) {
						continue
					}
				}
				times = append(times, slot.Time)
			}
			ds.Days = append(ds.Days, DaySlotView{
				Date:      day.Date,
				DateLabel: day.DateLabel,
				Times:     times,
			})
		}
		return ds, nil
	}

	switch dir {
	case "auto":
		morningSlots, err := loadDir("morning", cfg.Morning, func(mins int) bool {
			return mins < cfg.MorningCutoffMins
		})
		if err != nil {
			return ListSlotsOutput{}, err
		}
		eveningSlots, err := loadDir("evening", cfg.Evening, func(mins int) bool {
			return mins >= cfg.MorningCutoffMins
		})
		if err != nil {
			return ListSlotsOutput{}, err
		}
		out.Routes = []DirectionSlots{morningSlots, eveningSlots}
	case "morning":
		ds, err := loadDir("morning", cfg.Morning, nil)
		if err != nil {
			return ListSlotsOutput{}, err
		}
		out.Routes = []DirectionSlots{ds}
	case "evening":
		ds, err := loadDir("evening", cfg.Evening, nil)
		if err != nil {
			return ListSlotsOutput{}, err
		}
		out.Routes = []DirectionSlots{ds}
	default:
		return ListSlotsOutput{}, fmt.Errorf("invalid direction %q: expected auto, morning, or evening", in.Direction)
	}

	return out, nil
}

func handleBookTaxi(ctx context.Context, cfg *config.Config, client Client, in BookTaxiInput) (BookTaxiOutput, error) {
	if strings.TrimSpace(in.Time) == "" {
		return BookTaxiOutput{}, fmt.Errorf("time is required (HH:MM)")
	}
	timeMins, normTime, err := config.ParseHHMM(in.Time)
	if err != nil {
		return BookTaxiOutput{}, fmt.Errorf("invalid time %q: %w", in.Time, err)
	}

	dateStr, err := resolveDate(in.Date, client.Now())
	if err != nil {
		return BookTaxiOutput{}, err
	}

	route, resolvedDir, err := cfg.RouteForTime(in.Direction, timeMins)
	if err != nil {
		return BookTaxiOutput{}, err
	}

	sendEmail := true
	if in.SendEmail != nil {
		sendEmail = *in.SendEmail
	}

	booking, err := client.Book(ctx, stm.BookRequest{
		Route:      route,
		Date:       dateStr,
		Time:       normTime,
		ReturnTime: strings.TrimSpace(in.ReturnTime),
		SendEmail:  sendEmail,
	})
	if err != nil {
		return BookTaxiOutput{}, err
	}

	return BookTaxiOutput{
		Direction: resolvedDir,
		Booking:   booking,
	}, nil
}

func handleListReservations(ctx context.Context, cfg *config.Config, client Client, in ListReservationsInput) (ListReservationsOutput, error) {
	filter := strings.ToLower(strings.TrimSpace(in.Status))
	if filter == "" {
		filter = "upcoming"
	}
	switch filter {
	case "upcoming", "all", "completed", "cancelled":
	default:
		return ListReservationsOutput{}, fmt.Errorf("invalid status filter %q: expected upcoming, all, completed, or cancelled", in.Status)
	}

	all, err := client.ListReservations(ctx)
	if err != nil {
		return ListReservationsOutput{}, err
	}

	filtered := make([]stm.Reservation, 0, len(all))
	for _, r := range all {
		if filter == "all" || r.Status == filter {
			filtered = append(filtered, r)
		}
	}

	return ListReservationsOutput{
		Timezone:     cfg.Timezone,
		Count:        len(filtered),
		Reservations: filtered,
	}, nil
}

func handleRescheduleTaxi(ctx context.Context, client Client, in RescheduleTaxiInput) (*stm.RescheduleResult, error) {
	var targetDate string
	if strings.TrimSpace(in.NewDate) != "" {
		var err error
		targetDate, err = resolveDate(in.NewDate, client.Now())
		if err != nil {
			return nil, err
		}
	}
	sendEmail := true
	if in.SendEmail != nil {
		sendEmail = *in.SendEmail
	}
	return client.Reschedule(ctx, in.ReservationID, targetDate, in.NewTime, in.Direction, sendEmail)
}

func resolveDate(raw string, now time.Time) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	switch s {
	case "", "today", "aujourd'hui", "aujourdhui":
		return today.Format("2006-01-02"), nil
	case "tomorrow", "demain":
		return today.AddDate(0, 0, 1).Format("2006-01-02"), nil
	default:
		parsed, err := time.Parse("2006-01-02", s)
		if err != nil {
			return "", fmt.Errorf("invalid date %q: expected 'today', 'tomorrow', or 'YYYY-MM-DD'", raw)
		}
		return parsed.Format("2006-01-02"), nil
	}
}

func nonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
