package stm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/BaptTF/stm-taxibus-mcp/internal/config"
)

const (
	defaultUserAgent      = "Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0"
	defaultAcceptLanguage = "fr,fr-CA;q=0.9,en-US;q=0.7,en;q=0.5"
	maxResponseBytes      = 4 << 20 // 4 MiB
)

// Client interacts with the STM Taxibus web portal (taxicollectif.stm.info).
type Client struct {
	cfg        *config.Config
	httpClient *http.Client
	noRedir    *http.Client
	nowFunc    func() time.Time

	mu       sync.Mutex
	loggedIn bool
}

// BookRequest defines parameters for creating a Taxibus reservation.
type BookRequest struct {
	Route      config.Route
	Date       string // YYYY-MM-DD
	Time       string // HH:MM
	ReturnTime string // Optional HH:MM for same-day reverse trip
	SendEmail  bool
}

// BookResult returns the confirmed reservation(s) created by a Book call.
type BookResult struct {
	Departure         string        `json:"departure"`
	Destination       string        `json:"destination"`
	Date              string        `json:"date"`
	Time              string        `json:"time"`
	ReturnTime        string        `json:"return_time,omitempty"`
	Reservation       *Reservation  `json:"reservation,omitempty"`
	ReturnReservation *Reservation  `json:"return_reservation,omitempty"`
	CreatedBookings   []Reservation `json:"created_bookings,omitempty"`
	EmailConfirmation bool          `json:"email_confirmation"`
}

// NewClient constructs a new STM Taxibus client with cookie persistence.
func NewClient(cfg *config.Config) (*Client, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, fmt.Errorf("create cookie jar: %w", err)
	}

	// Pre-set cookie consent banner cookie just like a browser.
	if base, err := url.Parse(cfg.BaseURL); err == nil {
		jar.SetCookies(base, []*http.Cookie{
			{
				Name:  "Consentement_TB",
				Value: "1|" + time.Now().In(cfg.Location).Format("2006-01-02"),
				Path:  "/",
			},
		})
	}

	transport := http.DefaultTransport.(*http.Transport).Clone()
	httpClient := &http.Client{
		Jar:       jar,
		Transport: transport,
		Timeout:   30 * time.Second,
	}
	noRedir := &http.Client{
		Jar:       jar,
		Transport: transport,
		Timeout:   30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	return &Client{
		cfg:        cfg,
		httpClient: httpClient,
		noRedir:    noRedir,
		nowFunc:    func() time.Time { return time.Now().In(cfg.Location) },
	}, nil
}

// Now returns the current local time in the configured timezone.
func (c *Client) Now() time.Time {
	return c.nowFunc().In(c.cfg.Location)
}

// GetBookingForm fetches and parses the live slot availability page for a given route.
func (c *Client) GetBookingForm(ctx context.Context, route config.Route) (*BookingForm, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.getBookingFormLocked(ctx, route)
}

func (c *Client) getBookingFormLocked(ctx context.Context, route config.Route) (*BookingForm, error) {
	relURL := bookingFormPath(route)
	body, err := c.getAuthenticatedLocked(ctx, relURL, c.cfg.BaseURL+"/index.aspx?Action=Reservation")
	if err != nil {
		return nil, err
	}
	return ParseBookingForm(body, c.Now())
}

// ListReservations returns reservations from the user's "Mes réservations" page.
func (c *Client) ListReservations(ctx context.Context) ([]Reservation, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.listReservationsLocked(ctx)
}

func (c *Client) listReservationsLocked(ctx context.Context) ([]Reservation, error) {
	body, err := c.getAuthenticatedLocked(ctx, "/index.aspx?Action=Reservation", c.cfg.BaseURL+"/index.aspx")
	if err != nil {
		return nil, err
	}
	return ParseReservations(body)
}

// Book submits a reservation for the requested route, date, and time (plus optional return trip).
func (c *Client) Book(ctx context.Context, req BookRequest) (*BookResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.bookLocked(ctx, req)
}

func (c *Client) bookLocked(ctx context.Context, req BookRequest) (*BookResult, error) {
	// Capture existing upcoming reservation IDs before booking so we can identify newly created ones.
	beforeList, err := c.listReservationsLocked(ctx)
	if err != nil {
		return nil, fmt.Errorf("check existing reservations: %w", err)
	}
	existingIDs := make(map[string]bool, len(beforeList))
	for _, r := range beforeList {
		existingIDs[r.ID] = true
	}

	form, err := c.getBookingFormLocked(ctx, req.Route)
	if err != nil {
		return nil, fmt.Errorf("load booking form: %w", err)
	}

	day, outboundSlot, returnSlot, err := selectSlots(form, req.Date, req.Time, req.ReturnTime, c.Now())
	if err != nil {
		return nil, err
	}

	payload := buildBookingPayload(form, day.Index, outboundSlot.ID, returnSlot.ID, req.SendEmail)
	relURL := bookingFormPath(req.Route)
	fullURL := c.cfg.BaseURL + relURL

	// POST without following redirects so we can verify the 302 -> Action=Reservation confirmation.
	resp, body, err := c.doPostLocked(ctx, fullURL, fullURL, payload, false)
	if err != nil {
		return nil, fmt.Errorf("submit booking: %w", err)
	}

	// If session expired between GET and POST, login once and retry safely.
	if (resp.StatusCode == http.StatusOK && IsLoginPage(body)) ||
		(isRedirect(resp.StatusCode) && isLoginRedirect(resp.Header.Get("Location"))) {
		if err := c.loginLocked(ctx); err != nil {
			return nil, fmt.Errorf("re-authenticate before booking retry: %w", err)
		}
		// Refresh form to make sure hidden fields and slot IDs are current.
		form, err = c.getBookingFormLocked(ctx, req.Route)
		if err != nil {
			return nil, fmt.Errorf("reload booking form after login: %w", err)
		}
		day, outboundSlot, returnSlot, err = selectSlots(form, req.Date, req.Time, req.ReturnTime, c.Now())
		if err != nil {
			return nil, err
		}
		payload = buildBookingPayload(form, day.Index, outboundSlot.ID, returnSlot.ID, req.SendEmail)
		resp, body, err = c.doPostLocked(ctx, fullURL, fullURL, payload, false)
		if err != nil {
			return nil, fmt.Errorf("retry submit booking: %w", err)
		}
	}

	if isRedirect(resp.StatusCode) {
		loc := resp.Header.Get("Location")
		if !strings.Contains(loc, "Action=Reservation") {
			return nil, fmt.Errorf("unexpected booking redirect to %q (HTTP %d)", loc, resp.StatusCode)
		}
	} else if resp.StatusCode == http.StatusOK {
		if parsed, pErr := ParseBookingForm(body, c.Now()); pErr == nil && parsed.ErrorMessage != "" {
			return nil, fmt.Errorf("STM rejected booking: %s", parsed.ErrorMessage)
		}
		return nil, fmt.Errorf("booking did not redirect to reservations list (HTTP 200); check time/constraints on the STM portal")
	} else {
		return nil, fmt.Errorf("booking request failed with HTTP %d", resp.StatusCode)
	}

	// Verify booking appears in reservations list.
	afterList, err := c.listReservationsLocked(ctx)
	if err != nil {
		return nil, fmt.Errorf("booking submitted, but failed to verify reservation list: %w", err)
	}

	res := &BookResult{
		Departure:         firstNonEmpty(form.DepartureLabel, "#"+req.Route.ADP),
		Destination:       firstNonEmpty(form.DestinationLabel, "#"+req.Route.ADS),
		Date:              req.Date,
		Time:              outboundSlot.Time,
		ReturnTime:        returnSlot.Time,
		EmailConfirmation: req.SendEmail,
	}

	for i := range afterList {
		r := afterList[i]
		if existingIDs[r.ID] || r.Status != "upcoming" {
			continue
		}
		res.CreatedBookings = append(res.CreatedBookings, r)
		if r.Date == req.Date && r.Time == outboundSlot.Time && res.Reservation == nil {
			copyR := r
			res.Reservation = &copyR
		} else if returnSlot.Time != "" && r.Date == req.Date && r.Time == returnSlot.Time && res.ReturnReservation == nil {
			copyR := r
			res.ReturnReservation = &copyR
		}
	}

	if res.Reservation == nil && len(res.CreatedBookings) == 0 {
		return nil, fmt.Errorf("booking POST redirected, but no new upcoming reservation appeared for %s %s", req.Date, outboundSlot.Time)
	}

	return res, nil
}

// CancelReservation cancels an upcoming reservation by its booking ID (RID).
func (c *Client) CancelReservation(ctx context.Context, reservationID string) (*Reservation, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cancelReservationLocked(ctx, reservationID)
}

func (c *Client) cancelReservationLocked(ctx context.Context, reservationID string) (*Reservation, error) {
	rid := strings.TrimSpace(reservationID)
	if rid == "" {
		return nil, fmt.Errorf("reservation_id is required")
	}

	before, err := c.listReservationsLocked(ctx)
	if err != nil {
		return nil, fmt.Errorf("fetch reservations before cancel: %w", err)
	}
	var target *Reservation
	for i := range before {
		if before[i].ID == rid {
			copyR := before[i]
			target = &copyR
			break
		}
	}
	if target == nil {
		return nil, fmt.Errorf("reservation %q not found in recent reservations", rid)
	}
	if target.Status != "upcoming" || !target.Cancellable {
		return nil, fmt.Errorf("reservation %q is not cancellable (status: %s)", rid, target.Status)
	}

	cancelURL := fmt.Sprintf("%s/index.aspx?Action=Reservation_TCT_Suppression&RID=%s", c.cfg.BaseURL, url.QueryEscape(rid))
	referer := c.cfg.BaseURL + "/index.aspx?Action=Reservation"

	resp, body, err := c.doGetLocked(ctx, cancelURL, referer, false)
	if err != nil {
		return nil, fmt.Errorf("cancel request failed: %w", err)
	}

	if resp.StatusCode == http.StatusOK && IsLoginPage(body) {
		if err := c.loginLocked(ctx); err != nil {
			return nil, fmt.Errorf("re-authenticate before cancel retry: %w", err)
		}
		resp, body, err = c.doGetLocked(ctx, cancelURL, referer, false)
		if err != nil {
			return nil, fmt.Errorf("retry cancel request failed: %w", err)
		}
	}

	// If the site renders a confirmation form instead of cancelling on GET, submit it.
	if resp.StatusCode == http.StatusOK {
		action, method, formVals, found, parseErr := ParseGenericForm(body)
		if parseErr != nil {
			return nil, fmt.Errorf("parse cancel confirmation page: %w", parseErr)
		}
		if found && method == "POST" {
			postURL := cancelURL
			if action != "" {
				if base, uErr := url.Parse(cancelURL); uErr == nil {
					if rel, rErr := url.Parse(action); rErr == nil {
						postURL = base.ResolveReference(rel).String()
					}
				}
			}
			if _, _, err := c.doPostLocked(ctx, postURL, cancelURL, formVals, false); err != nil {
				return nil, fmt.Errorf("submit cancel confirmation: %w", err)
			}
		}
	} else if !isRedirect(resp.StatusCode) {
		return nil, fmt.Errorf("unexpected HTTP %d when cancelling reservation %q", resp.StatusCode, rid)
	}

	// Verify cancellation took effect.
	after, err := c.listReservationsLocked(ctx)
	if err != nil {
		return nil, fmt.Errorf("cancel submitted, but failed to verify reservations list: %w", err)
	}
	for _, r := range after {
		if r.ID == rid && r.Status == "upcoming" {
			return nil, fmt.Errorf("reservation %q is still upcoming after cancellation attempt", rid)
		}
	}

	target.Status = "cancelled"
	target.Cancellable = false
	return target, nil
}

// RescheduleResult holds the details of a completed reschedule operation.
type RescheduleResult struct {
	CancelledReservation *Reservation `json:"cancelled_reservation"`
	NewBooking           *BookResult  `json:"new_booking"`
	Direction            string       `json:"direction"`
}

// Reschedule safely replaces an existing upcoming reservation with a new date/time/direction.
// It validates availability and books the replacement BEFORE cancelling the old reservation,
// so the user is never left without a ride if the new slot is unavailable.
func (c *Client) Reschedule(ctx context.Context, reservationID, newDate, newTime, direction string, sendEmail bool) (*RescheduleResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	rid := strings.TrimSpace(reservationID)
	if rid == "" {
		return nil, fmt.Errorf("reservation_id is required")
	}

	existingList, err := c.listReservationsLocked(ctx)
	if err != nil {
		return nil, fmt.Errorf("load existing reservations: %w", err)
	}
	var oldRes *Reservation
	for i := range existingList {
		if existingList[i].ID == rid {
			copyR := existingList[i]
			oldRes = &copyR
			break
		}
	}
	if oldRes == nil {
		return nil, fmt.Errorf("reservation %q not found", rid)
	}
	if oldRes.Status != "upcoming" || !oldRes.Cancellable {
		return nil, fmt.Errorf("reservation %q cannot be rescheduled (status: %s)", rid, oldRes.Status)
	}

	targetDate := strings.TrimSpace(newDate)
	if targetDate == "" {
		targetDate = oldRes.Date
	}

	timeMins, normTime, err := config.ParseHHMM(newTime)
	if err != nil {
		return nil, fmt.Errorf("invalid new_time %q: %w", newTime, err)
	}

	var targetRoute config.Route
	var resolvedDir string
	if strings.EqualFold(strings.TrimSpace(direction), "keep") {
		if oldRes.ADP == "" || oldRes.ADS == "" || oldRes.LID == "" {
			return nil, fmt.Errorf("cannot keep direction: existing reservation %q is missing route parameters", rid)
		}
		targetRoute = config.Route{
			ADP:   oldRes.ADP,
			ADS:   oldRes.ADS,
			LID:   oldRes.LID,
			Label: fmt.Sprintf("%s -> %s", oldRes.Departure, oldRes.Destination),
		}
		resolvedDir = "keep"
	} else {
		targetRoute, resolvedDir, err = c.cfg.RouteForTime(direction, timeMins)
		if err != nil {
			return nil, err
		}
	}

	if targetDate == oldRes.Date && normTime == oldRes.Time &&
		targetRoute.ADP == oldRes.ADP && targetRoute.ADS == oldRes.ADS && targetRoute.LID == oldRes.LID {
		return nil, fmt.Errorf("reservation %q is already booked for %s at %s on the same route", rid, targetDate, normTime)
	}

	// Pre-flight check that the target slot exists before making any changes.
	form, err := c.getBookingFormLocked(ctx, targetRoute)
	if err != nil {
		return nil, fmt.Errorf("check availability for reschedule: %w", err)
	}
	if _, _, _, err := selectSlots(form, targetDate, normTime, "", c.Now()); err != nil {
		return nil, fmt.Errorf("cannot reschedule (old booking %s kept untouched): %w", rid, err)
	}

	// Book the new trip first so the user is never stranded if booking fails.
	newBooking, err := c.bookLocked(ctx, BookRequest{
		Route:     targetRoute,
		Date:      targetDate,
		Time:      normTime,
		SendEmail: sendEmail,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to book new slot (old booking %s kept untouched): %w", rid, err)
	}

	cancelled, err := c.cancelReservationLocked(ctx, rid)
	if err != nil {
		return nil, fmt.Errorf("new booking created (%s %s), but failed to cancel old reservation %s: %w", targetDate, normTime, rid, err)
	}

	return &RescheduleResult{
		CancelledReservation: cancelled,
		NewBooking:           newBooking,
		Direction:            resolvedDir,
	}, nil
}

// TrackTaxi queries the live vehicle tracking endpoint (Mon_Taxi).
func (c *Client) TrackTaxi(ctx context.Context) (*TrackStatus, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if _, err := c.getAuthenticatedLocked(ctx, "/index.aspx?Action=Mon_Taxi", c.cfg.BaseURL+"/index.aspx"); err != nil {
		return nil, fmt.Errorf("load Mon_Taxi page: %w", err)
	}
	script, err := c.getAuthenticatedLocked(ctx, "/js/Mon_Taxi_Carte_Dynamique.aspx", c.cfg.BaseURL+"/index.aspx?Action=Mon_Taxi")
	if err != nil {
		return nil, fmt.Errorf("fetch live vehicle status: %w", err)
	}
	status := ParseTrackScript(script)
	return &status, nil
}

func (c *Client) getAuthenticatedLocked(ctx context.Context, relURL, referer string) (string, error) {
	if !c.loggedIn {
		if err := c.loginLocked(ctx); err != nil {
			return "", err
		}
	}

	fullURL := c.cfg.BaseURL + relURL
	resp, body, err := c.doGetLocked(ctx, fullURL, referer, true)
	if err != nil {
		return "", err
	}
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("GET %s failed with HTTP %d", relURL, resp.StatusCode)
	}

	if IsLoginPage(body) {
		c.loggedIn = false
		if err := c.loginLocked(ctx); err != nil {
			return "", fmt.Errorf("re-login after session expiry: %w", err)
		}
		resp, body, err = c.doGetLocked(ctx, fullURL, referer, true)
		if err != nil {
			return "", err
		}
		if resp.StatusCode >= 400 {
			return "", fmt.Errorf("GET %s after re-login failed with HTTP %d", relURL, resp.StatusCode)
		}
		if IsLoginPage(body) {
			return "", errors.New("still redirected to login page after re-authentication")
		}
	}

	return body, nil
}

func (c *Client) loginLocked(ctx context.Context) error {
	loginPageURL := c.cfg.BaseURL + "/index.aspx"
	if _, _, err := c.doGetLocked(ctx, loginPageURL, "", true); err != nil {
		return fmt.Errorf("initialize login session: %w", err)
	}

	form := url.Values{
		"TXT_Courriel":    {c.cfg.Email},
		"TXT_Passe":       {c.cfg.Password},
		"Formulaire":      {"1"},
		"FBID":            {""},
		"TXT_Courriel_FB": {""},
		"trFBC":           {""},
		"caseSouvenir":    {"ON"},
		"cmdValider":      {"Se connecter"},
	}

	resp, body, err := c.doPostLocked(ctx, c.cfg.BaseURL+"/Valider_Login.aspx", loginPageURL, form, true)
	if err != nil {
		return fmt.Errorf("submit login: %w", err)
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("login failed with HTTP %d", resp.StatusCode)
	}
	if IsLoginPage(body) {
		if msg := ParseLoginError(body); msg != "" {
			return fmt.Errorf("STM login rejected: %s", msg)
		}
		return errors.New("STM login failed: invalid credentials or account inactive")
	}

	c.loggedIn = true
	return nil
}

func (c *Client) doGetLocked(ctx context.Context, fullURL, referer string, followRedirects bool) (*http.Response, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fullURL, nil)
	if err != nil {
		return nil, "", err
	}
	setBrowserHeaders(req, referer)
	return c.execute(req, followRedirects)
}

func (c *Client) doPostLocked(ctx context.Context, fullURL, referer string, form url.Values, followRedirects bool) (*http.Response, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fullURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, "", err
	}
	setBrowserHeaders(req, referer)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", c.cfg.BaseURL)
	return c.execute(req, followRedirects)
}

func (c *Client) execute(req *http.Request, followRedirects bool) (*http.Response, string, error) {
	hc := c.httpClient
	if !followRedirects {
		hc = c.noRedir
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return resp, "", err
	}
	return resp, string(raw), nil
}

func setBrowserHeaders(req *http.Request, referer string) {
	req.Header.Set("User-Agent", defaultUserAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", defaultAcceptLanguage)
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
}

func bookingFormPath(route config.Route) string {
	q := url.Values{}
	q.Set("Action", "Reservation_TCT_Choisir_Heure")
	q.Set("ADP", route.ADP)
	q.Set("ADS", route.ADS)
	q.Set("LID", route.LID)
	return "/index.aspx?" + q.Encode()
}

func selectSlots(form *BookingForm, targetDate, targetTime, returnTime string, now time.Time) (DaySchedule, Slot, Slot, error) {
	_, normOut, err := config.ParseHHMM(targetTime)
	if err != nil {
		return DaySchedule{}, Slot{}, Slot{}, fmt.Errorf("invalid departure time %q: %w", targetTime, err)
	}

	var normRet string
	if strings.TrimSpace(returnTime) != "" {
		_, normRet, err = config.ParseHHMM(returnTime)
		if err != nil {
			return DaySchedule{}, Slot{}, Slot{}, fmt.Errorf("invalid return_time %q: %w", returnTime, err)
		}
	}

	var day *DaySchedule
	var availableDates []string
	for i := range form.Days {
		availableDates = append(availableDates, form.Days[i].Date)
		if form.Days[i].Date == targetDate {
			day = &form.Days[i]
		}
	}
	if day == nil {
		return DaySchedule{}, Slot{}, Slot{}, fmt.Errorf("date %q is outside the bookable window (%s)", targetDate, strings.Join(availableDates, ", "))
	}

	if len(day.OutboundSlots) == 0 {
		return DaySchedule{}, Slot{}, Slot{}, fmt.Errorf("no Taxibus departures available on %s (%s) for %s -> %s",
			day.Date, day.DateLabel, form.DepartureLabel, form.DestinationLabel)
	}

	var outSlot *Slot
	for i := range day.OutboundSlots {
		if day.OutboundSlots[i].Time == normOut {
			outSlot = &day.OutboundSlots[i]
			break
		}
	}
	if outSlot == nil {
		hint := ""
		if targetDate == now.Format("2006-01-02") {
			hint = " (STM requires booking at least 30 minutes in advance)"
		}
		return DaySchedule{}, Slot{}, Slot{}, fmt.Errorf("time %s is not available on %s%s; nearest available times: %s",
			normOut, targetDate, hint, strings.Join(nearestTimes(day.OutboundSlots, normOut, 6), ", "))
	}

	var retSlot Slot
	if normRet != "" {
		found := false
		for _, s := range day.ReturnSlots {
			if s.Time == normRet {
				retSlot = s
				found = true
				break
			}
		}
		if !found {
			return DaySchedule{}, Slot{}, Slot{}, fmt.Errorf("return time %s is not available on %s; nearest available return times: %s",
				normRet, targetDate, strings.Join(nearestTimes(day.ReturnSlots, normRet, 6), ", "))
		}
		outMins, _, _ := config.ParseHHMM(outSlot.Time)
		retMins, _, _ := config.ParseHHMM(retSlot.Time)
		if retMins < outMins+59 {
			return DaySchedule{}, Slot{}, Slot{}, fmt.Errorf("return time %s must be at least 59 minutes after departure time %s (book separately if needed)",
				retSlot.Time, outSlot.Time)
		}
	}

	return *day, *outSlot, retSlot, nil
}

func buildBookingPayload(form *BookingForm, dayIndex int, outboundSlotID, returnSlotID string, sendEmail bool) url.Values {
	vals := url.Values{}
	for k, v := range form.Defaults {
		if k == "caseCourriel" {
			continue
		}
		// Keep all comboAller_*/comboRetour_*/comboRetour_Temp_* blank by default.
		if reComboAller.MatchString(k) || reComboRetour.MatchString(k) || strings.HasPrefix(k, "comboRetour_Temp_") {
			vals.Set(k, "")
			continue
		}
		vals.Set(k, v)
	}
	vals.Set(fmt.Sprintf("comboAller_%d", dayIndex), outboundSlotID)
	if returnSlotID != "" {
		vals.Set(fmt.Sprintf("comboRetour_%d", dayIndex), returnSlotID)
	}
	if sendEmail {
		vals.Set("caseCourriel", "ON")
	}
	return vals
}

func nearestTimes(slots []Slot, targetHHMM string, limit int) []string {
	if len(slots) == 0 {
		return []string{"none"}
	}
	targetMins, _, err := config.ParseHHMM(targetHHMM)
	if err != nil {
		out := make([]string, 0, min(limit, len(slots)))
		for i := 0; i < len(slots) && i < limit; i++ {
			out = append(out, slots[i].Time)
		}
		return out
	}

	type scored struct {
		time string
		diff int
	}
	items := make([]scored, 0, len(slots))
	for _, s := range slots {
		m, _, err := config.ParseHHMM(s.Time)
		if err != nil {
			continue
		}
		d := m - targetMins
		if d < 0 {
			d = -d
		}
		items = append(items, scored{time: s.Time, diff: d})
	}
	sort.SliceStable(items, func(i, j int) bool {
		return items[i].diff < items[j].diff
	})
	if len(items) > limit {
		items = items[:limit]
	}
	// Present chronologically for readability.
	sort.Slice(items, func(i, j int) bool {
		return items[i].time < items[j].time
	})
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.time
	}
	return out
}

func isRedirect(status int) bool {
	return status >= 300 && status < 400
}

func isLoginRedirect(loc string) bool {
	low := strings.ToLower(strings.TrimSpace(loc))
	return low == "/" || low == "/index.aspx" || strings.Contains(low, "valider_login")
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
