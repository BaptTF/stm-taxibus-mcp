package stm

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"
)

// Slot represents a single bookable departure or return time in a dropdown.
type Slot struct {
	ID   string `json:"id"`
	Time string `json:"time"` // HH:MM
}

// DaySchedule represents one bookable day row on the Choisir_Heure page.
type DaySchedule struct {
	Index         int    `json:"index"`
	Date          string `json:"date"`       // YYYY-MM-DD
	DateLabel     string `json:"date_label"` // French display label from site
	OutboundSlots []Slot `json:"outbound_slots"`
	ReturnSlots   []Slot `json:"return_slots"`
}

// BookingForm represents the parsed Choisir_Heure HTML page.
type BookingForm struct {
	DepartureLabel   string
	DestinationLabel string
	Action           string
	Days             []DaySchedule
	// Defaults preserves every form input/select present on the page so POST matches browser behavior.
	Defaults map[string]string
	// ErrorMessage holds any visible server-side error rendered on the page.
	ErrorMessage string
}

// Reservation represents a single Taxibus booking card from Action=Reservation.
type Reservation struct {
	ID          string `json:"id"`
	Status      string `json:"status"` // "upcoming", "completed", "cancelled", or raw lowercase
	StatusLabel string `json:"status_label"`
	Date        string `json:"date"` // YYYY-MM-DD
	Time        string `json:"time"` // HH:MM
	RawDateTime string `json:"raw_datetime"`
	BookedAt    string `json:"booked_at,omitempty"`
	BookedBy    string `json:"booked_by,omitempty"`
	Line        string `json:"line,omitempty"`
	Departure   string `json:"departure"`
	Destination string `json:"destination"`
	ADP         string `json:"adp,omitempty"`
	ADS         string `json:"ads,omitempty"`
	LID         string `json:"lid,omitempty"`
	Cancellable bool   `json:"cancellable"`
}

// TrackStatus holds the parsed status from Mon_Taxi_Carte_Dynamique.aspx.
type TrackStatus struct {
	Message    string    `json:"message,omitempty"`
	Refreshing bool      `json:"refreshing"`
	Vehicles   []Vehicle `json:"vehicles,omitempty"`
	RawScript  string    `json:"raw_script,omitempty"`
}

// Vehicle represents a tracked vehicle marker parsed from the live map script.
type Vehicle struct {
	ID        string  `json:"id,omitempty"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

var frenchMonths = map[string]time.Month{
	"janvier":   time.January,
	"février":   time.February,
	"fevrier":   time.February,
	"mars":      time.March,
	"avril":     time.April,
	"mai":       time.May,
	"juin":      time.June,
	"juillet":   time.July,
	"août":      time.August,
	"aout":      time.August,
	"septembre": time.September,
	"octobre":   time.October,
	"novembre":  time.November,
	"décembre":  time.December,
	"decembre":  time.December,
}

var (
	reFrenchDateNoYear = regexp.MustCompile(`(?i)\b(\d{1,2})(?:er)?\s+([a-zàâäéèêëîïôöùûüç]+)\b`)
	reFrenchDateYear   = regexp.MustCompile(`(?i)\b(\d{1,2})(?:er)?\s+([a-zàâäéèêëîïôöùûüç]+)\s+(\d{4})\s*@\s*(\d{1,2}:\d{2})\b`)
	reComboAller       = regexp.MustCompile(`^comboAller_(\d+)$`)
	reComboRetour      = regexp.MustCompile(`^comboRetour_(\d+)$`)
	reSpnMessage       = regexp.MustCompile(`document\.getElementById\(['"]spnMessage['"]\)\.innerHTML\s*=\s*'((?:\\'|[^'])*)'`)
	reBolRefresh       = regexp.MustCompile(`bolRefresh\s*=\s*(true|false)`)
	reVehicleCall      = regexp.MustCompile(`(?:ajoute_vehicule|deplace_vehicule|Ajoute_Vehicule|Deplace_Vehicule)\s*\(\s*['"]?([^'",)]*)['"]?\s*,\s*([-0-9.]+)\s*,\s*([-0-9.]+)`)
)

// IsLoginPage returns true if the HTML document is the STM Taxibus login screen.
func IsLoginPage(body string) bool {
	return strings.Contains(body, `name="Form_Login"`) ||
		strings.Contains(body, `action="Valider_Login.aspx"`) ||
		(strings.Contains(body, `name="TXT_Courriel"`) && strings.Contains(body, `name="TXT_Passe"`))
}

// ParseBookingForm extracts stop labels, bookable day schedules, and default form fields
// from the Reservation_TCT_Choisir_Heure HTML page.
func ParseBookingForm(rawHTML string, now time.Time) (*BookingForm, error) {
	doc, err := html.Parse(strings.NewReader(rawHTML))
	if err != nil {
		return nil, fmt.Errorf("parse booking form HTML: %w", err)
	}

	formNode := findElement(doc, func(n *html.Node) bool {
		return n.Type == html.ElementNode && n.Data == "form" && getAttr(n, "name") == "Form_Heure"
	})
	if formNode == nil {
		return nil, fmt.Errorf("booking form Form_Heure not found in HTML")
	}

	bf := &BookingForm{
		Action:   getAttr(formNode, "action"),
		Defaults: make(map[string]string),
	}

	// Capture any visible error banner (divErreur / spnErreur / Message_Info_Bulle_Erreur).
	if errNode := findElement(doc, func(n *html.Node) bool {
		if n.Type != html.ElementNode {
			return false
		}
		id := getAttr(n, "id")
		cls := getAttr(n, "class")
		if id != "spnErreur" && !strings.Contains(cls, "Message_Info_Bulle_Erreur") {
			return false
		}
		return !hasHiddenAncestor(n)
	}); errNode != nil {
		if msg := cleanText(nodeText(errNode)); msg != "" {
			bf.ErrorMessage = msg
		}
	}

	// STM's legacy HTML4 contains mismatched <div> tags inside Form_Heure that cause the
	// HTML5 tree builder to close <form> early while browsers still associate subsequent
	// fields with Form_Heure until </form>. Parse the slice between <form ...Form_Heure>
	// and </form> so every browser-submitted field (e.g. comboPaiement, comboInter,
	// caseCourriel, TXT_Equipement) is captured verbatim.
	fieldRoot := doc
	if frag, ok := sliceFormFragment(rawHTML, "Form_Heure"); ok {
		if parsedFrag, fErr := html.Parse(strings.NewReader(frag)); fErr == nil {
			fieldRoot = parsedFrag
		}
	}

	walk(fieldRoot, func(n *html.Node) {
		if n.Type != html.ElementNode {
			return
		}
		switch n.Data {
		case "input":
			name := getAttr(n, "name")
			if name == "" {
				return
			}
			typ := strings.ToLower(getAttr(n, "type"))
			switch typ {
			case "button", "submit", "reset", "image":
				return
			case "checkbox", "radio":
				if hasAttr(n, "checked") {
					val := getAttr(n, "value")
					if val == "" {
						val = "on"
					}
					bf.Defaults[name] = val
				}
			default:
				bf.Defaults[name] = getAttr(n, "value")
			}
		case "select":
			name := getAttr(n, "name")
			if name == "" {
				return
			}
			bf.Defaults[name] = selectedOptionValue(n)
		}
	})

	// Extract Departure & Destination stop display strings.
	bf.DepartureLabel, bf.DestinationLabel = extractStopLabels(fieldRoot)

	// Find every visible comboAller_N dropdown and locate its enclosing day row.
	// Note: the last visible day row omits the Ligne_Bas divider class, so we anchor on
	// comboAller_N directly rather than requiring Ligne_Bas.
	allerSelects := findAllElements(fieldRoot, func(n *html.Node) bool {
		return n.Type == html.ElementNode && n.Data == "select" && reComboAller.MatchString(getAttr(n, "name"))
	})

	seenIdx := make(map[int]bool)
	for _, allerSel := range allerSelects {
		if hasHiddenAncestor(allerSel) {
			continue
		}
		m := reComboAller.FindStringSubmatch(getAttr(allerSel, "name"))
		idx, err := strconv.Atoi(m[1])
		if err != nil || seenIdx[idx] {
			continue
		}
		seenIdx[idx] = true

		row := findAncestor(allerSel, func(n *html.Node) bool {
			return n.Type == html.ElementNode && n.Data == "div" &&
				strings.Contains(getAttr(n, "class"), "colonne_3_tier")
		})
		if row == nil {
			continue
		}

		labelNode := findElement(row, func(c *html.Node) bool {
			return c.Type == html.ElementNode && c.Data == "div" && strings.Contains(getAttr(c, "class"), "Tag_Jour_Reservation")
		})
		dateLabel := extractDayLabel(labelNode)
		resolvedDate, err := resolveFrenchDayLabel(dateLabel, now, idx)
		if err != nil {
			resolvedDate = now.AddDate(0, 0, idx).Format("2006-01-02")
		}

		retourName := fmt.Sprintf("comboRetour_%d", idx)
		retourSel := findElement(row, func(c *html.Node) bool {
			return c.Type == html.ElementNode && c.Data == "select" && getAttr(c, "name") == retourName
		})

		bf.Days = append(bf.Days, DaySchedule{
			Index:         idx,
			Date:          resolvedDate,
			DateLabel:     dateLabel,
			OutboundSlots: parseSelectSlots(allerSel),
			ReturnSlots:   parseSelectSlots(retourSel),
		})
	}

	return bf, nil
}

func sliceFormFragment(rawHTML, formName string) (string, bool) {
	lower := strings.ToLower(rawHTML)
	needle := `name="` + strings.ToLower(formName) + `"`
	idx := strings.Index(lower, needle)
	if idx < 0 {
		return "", false
	}
	start := strings.LastIndex(lower[:idx], "<form")
	if start < 0 {
		return "", false
	}
	endRel := strings.Index(lower[start:], "</form>")
	if endRel < 0 {
		return "", false
	}
	return rawHTML[start : start+endRel+len("</form>")], true
}

// ParseReservations extracts all Taxibus reservations from the Action=Reservation HTML page.
func ParseReservations(rawHTML string) ([]Reservation, error) {
	doc, err := html.Parse(strings.NewReader(rawHTML))
	if err != nil {
		return nil, fmt.Errorf("parse reservations HTML: %w", err)
	}

	tctRoot := findElement(doc, func(n *html.Node) bool {
		return n.Type == html.ElementNode && n.Data == "div" && getAttr(n, "id") == "divContenu_TCT"
	})
	if tctRoot == nil {
		tctRoot = doc
	}

	// Each reservation card contains a div with id="divBooking_<RID>".
	detailDivs := findAllElements(tctRoot, func(n *html.Node) bool {
		return n.Type == html.ElementNode && n.Data == "div" && strings.HasPrefix(getAttr(n, "id"), "divBooking_")
	})

	var results []Reservation
	for _, detailDiv := range detailDivs {
		rid := strings.TrimPrefix(getAttr(detailDiv, "id"), "divBooking_")
		card := findAncestor(detailDiv, func(n *html.Node) bool {
			if n.Type != html.ElementNode || n.Data != "div" {
				return false
			}
			cls := getAttr(n, "class")
			return strings.Contains(cls, "Pad_10") && strings.Contains(cls, "Coin_Rond") && strings.Contains(cls, "Texte_Moyen")
		})
		if card == nil {
			continue
		}

		res := Reservation{ID: rid}

		// Status from card name + badge text.
		cardName := getAttr(card, "name")
		badgeDiv := findElement(card, func(n *html.Node) bool {
			return n.Type == html.ElementNode && n.Data == "div" &&
				strings.Contains(getAttr(n, "class"), "Texte_Petit") &&
				strings.Contains(getAttr(n, "class"), "Coin_Rond") &&
				strings.Contains(getAttr(n, "style"), "max-width:100px")
		})
		if badgeDiv != nil {
			res.StatusLabel = cleanText(nodeText(badgeDiv))
		}
		res.Status = normalizeStatus(cardName, res.StatusLabel)

		// Date/time heading: <b>Mercredi 16 décembre 2026 @ 16:55</b>
		if dateNode := findElement(card, func(n *html.Node) bool {
			return n.Type == html.ElementNode && n.Data == "b" && strings.Contains(nodeText(n), "@")
		}); dateNode != nil {
			raw := cleanText(nodeText(dateNode))
			res.RawDateTime = raw
			if d, t, ok := parseFrenchDateTimeWithYear(raw); ok {
				res.Date = d
				res.Time = t
			}
		}

		// Detail fields inside divBooking_<RID>.
		for _, child := range findAllElements(detailDiv, func(n *html.Node) bool {
			return n.Type == html.ElementNode && n.Data == "div" && n != detailDiv
		}) {
			txt := cleanText(nodeText(child))
			if strings.HasPrefix(txt, "Réservé le") {
				res.BookedAt = strings.TrimSpace(strings.TrimPrefix(txt, "Réservé le"))
			} else if strings.HasPrefix(txt, "Réservé par") {
				res.BookedBy = strings.TrimSpace(strings.TrimPrefix(txt, "Réservé par"))
			}
		}

		// Line description.
		for _, div := range findAllElements(card, func(n *html.Node) bool {
			return n.Type == html.ElementNode && n.Data == "div" && strings.Contains(getAttr(n, "class"), "Texte_Petit")
		}) {
			txt := cleanText(nodeText(div))
			if strings.HasPrefix(txt, "Ligne ") && !strings.Contains(txt, "Départ:") {
				res.Line = txt
				break
			}
		}

		// Departure & Destination stops (two div.Description_Reservation elements).
		stopDivs := findAllElements(card, func(n *html.Node) bool {
			return n.Type == html.ElementNode && n.Data == "div" && strings.Contains(getAttr(n, "class"), "Description_Reservation")
		})
		if len(stopDivs) >= 1 {
			res.Departure = cleanText(nodeText(stopDivs[0]))
		}
		if len(stopDivs) >= 2 {
			res.Destination = cleanText(nodeText(stopDivs[1]))
		}

		// Links: copy route (ADP/ADS/LID) and cancel (Reservation_TCT_Suppression).
		for _, a := range findAllElements(card, func(n *html.Node) bool {
			return n.Type == html.ElementNode && n.Data == "a"
		}) {
			href := getAttr(a, "href")
			if strings.Contains(href, "Action=Reservation_TCT_Choisir_Heure") {
				if u, err := url.Parse(href); err == nil {
					q := u.Query()
					res.ADP = q.Get("ADP")
					res.ADS = q.Get("ADS")
					res.LID = q.Get("LID")
				}
			}
			if strings.Contains(href, "Action=Reservation_TCT_Suppression") && strings.Contains(href, rid) {
				res.Cancellable = true
			}
		}

		results = append(results, res)
	}

	return results, nil
}

// ParseGenericForm extracts the first non-login form's action, method, and default inputs.
// Used if a confirmation page (e.g. for cancellation) returns a POST form.
func ParseGenericForm(rawHTML string) (action, method string, values url.Values, found bool, err error) {
	doc, err := html.Parse(strings.NewReader(rawHTML))
	if err != nil {
		return "", "", nil, false, err
	}
	form := findElement(doc, func(n *html.Node) bool {
		return n.Type == html.ElementNode && n.Data == "form" && getAttr(n, "name") != "Form_Login"
	})
	if form == nil {
		return "", "", nil, false, nil
	}
	action = getAttr(form, "action")
	method = strings.ToUpper(getAttr(form, "method"))
	if method == "" {
		method = "POST"
	}
	values = url.Values{}
	walk(form, func(n *html.Node) {
		if n.Type != html.ElementNode {
			return
		}
		switch n.Data {
		case "input":
			name := getAttr(n, "name")
			if name == "" {
				return
			}
			typ := strings.ToLower(getAttr(n, "type"))
			switch typ {
			case "button", "reset", "image":
				return
			case "checkbox", "radio":
				if hasAttr(n, "checked") {
					val := getAttr(n, "value")
					if val == "" {
						val = "on"
					}
					values.Set(name, val)
				}
			default:
				values.Set(name, getAttr(n, "value"))
			}
		case "select":
			if name := getAttr(n, "name"); name != "" {
				values.Set(name, selectedOptionValue(n))
			}
		}
	})
	return action, method, values, true, nil
}

// ParseLoginError extracts any visible error text from a failed login page.
func ParseLoginError(rawHTML string) string {
	doc, err := html.Parse(strings.NewReader(rawHTML))
	if err != nil {
		return ""
	}
	errNode := findElement(doc, func(n *html.Node) bool {
		if n.Type != html.ElementNode {
			return false
		}
		cls := getAttr(n, "class")
		id := getAttr(n, "id")
		return strings.Contains(cls, "Erreur") || strings.Contains(cls, "erreur") ||
			id == "divErreur" || id == "spnErreur"
	})
	if errNode == nil || isHiddenStyle(getAttr(errNode, "style")) {
		return ""
	}
	return cleanText(nodeText(errNode))
}

// ParseTrackScript parses the JavaScript payload returned by js/Mon_Taxi_Carte_Dynamique.aspx.
func ParseTrackScript(script string) TrackStatus {
	status := TrackStatus{}
	if m := reBolRefresh.FindStringSubmatch(script); len(m) == 2 {
		status.Refreshing = m[1] == "true"
	}
	if m := reSpnMessage.FindStringSubmatch(script); len(m) == 2 {
		msg := strings.ReplaceAll(m[1], `\'`, `'`)
		msg = strings.ReplaceAll(msg, `\"`, `"`)
		status.Message = cleanText(stripHTMLTags(msg))
	}
	for _, m := range reVehicleCall.FindAllStringSubmatch(script, -1) {
		lat, err1 := strconv.ParseFloat(m[2], 64)
		lon, err2 := strconv.ParseFloat(m[3], 64)
		if err1 == nil && err2 == nil {
			status.Vehicles = append(status.Vehicles, Vehicle{
				ID:        strings.TrimSpace(m[1]),
				Latitude:  lat,
				Longitude: lon,
			})
		}
	}
	if status.Message == "" && len(status.Vehicles) == 0 {
		trimmed := strings.TrimSpace(script)
		if len(trimmed) > 300 {
			trimmed = trimmed[:300]
		}
		status.RawScript = trimmed
	}
	return status
}

func extractStopLabels(formNode *html.Node) (depart, dest string) {
	divs := findAllElements(formNode, func(n *html.Node) bool {
		return n.Type == html.ElementNode && n.Data == "div" && strings.Contains(getAttr(n, "class"), "col-md-3")
	})
	for _, d := range divs {
		txt := cleanText(nodeText(d))
		if strings.Contains(txt, "Départ:") {
			if sib := nextElementSibling(d); sib != nil {
				depart = cleanText(nodeText(sib))
			}
		} else if strings.Contains(txt, "Destination:") {
			if sib := nextElementSibling(d); sib != nil {
				dest = cleanText(nodeText(sib))
			}
		}
	}
	return depart, dest
}

func extractDayLabel(n *html.Node) string {
	if n == nil {
		return ""
	}
	var b strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode {
			// Stop at <br>, <span> (Copier les heures), or nested <div> (divCommentaire).
			if c.Data == "br" || c.Data == "span" || c.Data == "div" {
				break
			}
			b.WriteString(nodeText(c))
		} else if c.Type == html.TextNode {
			b.WriteString(c.Data)
		}
	}
	return cleanText(b.String())
}

func resolveFrenchDayLabel(label string, now time.Time, fallbackOffset int) (string, error) {
	m := reFrenchDateNoYear.FindStringSubmatch(label)
	if len(m) != 3 {
		return "", fmt.Errorf("cannot parse French day label %q", label)
	}
	day, err := strconv.Atoi(m[1])
	if err != nil {
		return "", err
	}
	month, ok := frenchMonths[strings.ToLower(m[2])]
	if !ok {
		return "", fmt.Errorf("unknown French month %q", m[2])
	}

	loc := now.Location()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	best := time.Time{}
	bestDiff := time.Duration(1<<62 - 1)
	for _, year := range []int{today.Year() - 1, today.Year(), today.Year() + 1} {
		cand := time.Date(year, month, day, 0, 0, 0, 0, loc)
		if cand.Month() != month || cand.Day() != day {
			continue
		}
		diff := cand.Sub(today)
		if diff < 0 {
			diff = -diff
		}
		if diff < bestDiff {
			bestDiff = diff
			best = cand
		}
	}
	if best.IsZero() {
		return today.AddDate(0, 0, fallbackOffset).Format("2006-01-02"), nil
	}
	return best.Format("2006-01-02"), nil
}

func parseFrenchDateTimeWithYear(raw string) (string, string, bool) {
	m := reFrenchDateYear.FindStringSubmatch(raw)
	if len(m) != 5 {
		return "", "", false
	}
	day, err1 := strconv.Atoi(m[1])
	year, err2 := strconv.Atoi(m[3])
	month, ok := frenchMonths[strings.ToLower(m[2])]
	if err1 != nil || err2 != nil || !ok {
		return "", "", false
	}
	timeParts := strings.Split(m[4], ":")
	if len(timeParts) != 2 {
		return "", "", false
	}
	h, err3 := strconv.Atoi(timeParts[0])
	min, err4 := strconv.Atoi(timeParts[1])
	if err3 != nil || err4 != nil {
		return "", "", false
	}
	return fmt.Sprintf("%04d-%02d-%02d", year, int(month), day), fmt.Sprintf("%02d:%02d", h, min), true
}

func parseSelectSlots(sel *html.Node) []Slot {
	if sel == nil {
		return nil
	}
	var slots []Slot
	for _, opt := range findAllElements(sel, func(n *html.Node) bool {
		return n.Type == html.ElementNode && n.Data == "option"
	}) {
		val := strings.TrimSpace(getAttr(opt, "value"))
		if val == "" {
			continue
		}
		txt := cleanText(nodeText(opt))
		slots = append(slots, Slot{ID: val, Time: txt})
	}
	return slots
}

func selectedOptionValue(sel *html.Node) string {
	var firstVal string
	haveFirst := false
	for _, opt := range findAllElements(sel, func(n *html.Node) bool {
		return n.Type == html.ElementNode && n.Data == "option"
	}) {
		val := getAttr(opt, "value")
		if !haveFirst {
			firstVal = val
			haveFirst = true
		}
		if hasAttr(opt, "selected") {
			return val
		}
	}
	return firstVal
}

func normalizeStatus(cardName, label string) string {
	low := strings.ToLower(strings.TrimSpace(label))
	switch {
	case strings.Contains(low, "venir"):
		return "upcoming"
	case strings.Contains(low, "termin") || cardName == "divTermine_TCT":
		return "completed"
	case strings.Contains(low, "annul") || cardName == "divAnnulation_TCT":
		return "cancelled"
	case low != "":
		return low
	default:
		return "unknown"
	}
}

func isHiddenStyle(style string) bool {
	s := strings.ToLower(strings.ReplaceAll(style, " ", ""))
	return strings.Contains(s, "display:none")
}

func hasHiddenAncestor(n *html.Node) bool {
	for cur := n; cur != nil; cur = cur.Parent {
		if cur.Type == html.ElementNode && isHiddenStyle(getAttr(cur, "style")) {
			return true
		}
	}
	return false
}

func stripHTMLTags(s string) string {
	doc, err := html.Parse(strings.NewReader(s))
	if err != nil {
		return s
	}
	return nodeText(doc)
}

func walk(n *html.Node, fn func(*html.Node)) {
	fn(n)
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		walk(c, fn)
	}
}

func findElement(root *html.Node, pred func(*html.Node) bool) *html.Node {
	if root == nil {
		return nil
	}
	if pred(root) {
		return root
	}
	for c := root.FirstChild; c != nil; c = c.NextSibling {
		if found := findElement(c, pred); found != nil {
			return found
		}
	}
	return nil
}

func findAllElements(root *html.Node, pred func(*html.Node) bool) []*html.Node {
	var out []*html.Node
	if root == nil {
		return out
	}
	walk(root, func(n *html.Node) {
		if pred(n) {
			out = append(out, n)
		}
	})
	return out
}

func findAncestor(n *html.Node, pred func(*html.Node) bool) *html.Node {
	for p := n.Parent; p != nil; p = p.Parent {
		if pred(p) {
			return p
		}
	}
	return nil
}

func nextElementSibling(n *html.Node) *html.Node {
	for s := n.NextSibling; s != nil; s = s.NextSibling {
		if s.Type == html.ElementNode {
			return s
		}
	}
	return nil
}

func getAttr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			return a.Val
		}
	}
	return ""
}

func hasAttr(n *html.Node, key string) bool {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			return true
		}
	}
	return false
}

func nodeText(n *html.Node) string {
	if n == nil {
		return ""
	}
	var b strings.Builder
	walk(n, func(c *html.Node) {
		if c.Type == html.TextNode {
			b.WriteString(c.Data)
		}
	})
	return b.String()
}

func cleanText(s string) string {
	s = strings.ReplaceAll(s, "\u00a0", " ")
	return strings.Join(strings.Fields(s), " ")
}
