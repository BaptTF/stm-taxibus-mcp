package stm

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BaptTF/stm-taxibus-mcp/internal/config"
)

type fakeSTMServer struct {
	mu               sync.Mutex
	server           *httptest.Server
	validSession     string
	loginCount       int
	nextID           int
	reservations     []Reservation
	expireNextAction bool
	cancelViaForm    bool
}

func newFakeSTMServer(t *testing.T) *fakeSTMServer {
	t.Helper()
	f := &fakeSTMServer{
		validSession: "sess-1",
		nextID:       10,
	}
	f.server = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeSTMServer) isAuthed(r *http.Request) bool {
	c, err := r.Cookie("ASP.NET_SessionId")
	return err == nil && c.Value == f.validSession
}

func (f *fakeSTMServer) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if r.URL.Path == "/Valider_Login.aspx" && r.Method == http.MethodPost {
		_ = r.ParseForm()
		if r.FormValue("TXT_Courriel") == "rider@example.com" && r.FormValue("TXT_Passe") == "secret-pass" {
			f.loginCount++
			f.validSession = fmt.Sprintf("sess-%d", f.loginCount)
			http.SetCookie(w, &http.Cookie{Name: "ASP.NET_SessionId", Value: f.validSession, Path: "/"})
			http.Redirect(w, r, "/index.aspx?Action=Reservation", http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`<form name="Form_Login" action="Valider_Login.aspx"><div class="Erreur">Identifiants invalides</div></form>`))
		return
	}

	action := r.URL.Query().Get("Action")
	if r.URL.Path == "/index.aspx" && action == "" {
		http.SetCookie(w, &http.Cookie{Name: "ASP.NET_SessionId", Value: "anon", Path: "/"})
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`<form name="Form_Login" action="Valider_Login.aspx"><input name="TXT_Courriel"><input name="TXT_Passe"></form>`))
		return
	}

	if f.expireNextAction && action != "" {
		f.expireNextAction = false
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`<form name="Form_Login" action="Valider_Login.aspx"><input name="TXT_Courriel"><input name="TXT_Passe"></form>`))
		return
	}

	if !f.isAuthed(r) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`<form name="Form_Login" action="Valider_Login.aspx"><input name="TXT_Courriel"><input name="TXT_Passe"></form>`))
		return
	}

	switch {
	case r.URL.Path == "/index.aspx" && action == "Reservation":
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(f.renderReservations()))

	case r.URL.Path == "/index.aspx" && action == "Reservation_TCT_Choisir_Heure":
		adp := r.URL.Query().Get("ADP")
		ads := r.URL.Query().Get("ADS")
		lid := r.URL.Query().Get("LID")
		if r.Method == http.MethodGet {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(f.renderBookingForm(adp, ads, lid)))
			return
		}
		if r.Method == http.MethodPost {
			_ = r.ParseForm()
			if slotID := r.FormValue("comboAller_0"); slotID != "" {
				slotTime := slotTimeForID(slotID)
				f.nextID++
				f.reservations = append([]Reservation{{
					ID:          fmt.Sprintf("20261230-999999-%d-A", f.nextID),
					Status:      "upcoming",
					StatusLabel: "À Venir",
					Date:        "2026-12-30",
					Time:        slotTime,
					Departure:   "#" + adp + " - Stop " + adp,
					Destination: "#" + ads + " - Stop " + ads,
					ADP:         adp,
					ADS:         ads,
					LID:         lid,
					Cancellable: true,
				}}, f.reservations...)
			}
			if retID := r.FormValue("comboRetour_0"); retID != "" {
				retTime := slotTimeForID(retID)
				f.nextID++
				f.reservations = append([]Reservation{{
					ID:          fmt.Sprintf("20261230-999999-%d-R", f.nextID),
					Status:      "upcoming",
					StatusLabel: "À Venir",
					Date:        "2026-12-30",
					Time:        retTime,
					Departure:   "#" + ads + " - Stop " + ads,
					Destination: "#" + adp + " - Stop " + adp,
					ADP:         ads,
					ADS:         adp,
					LID:         r.FormValue("TXT_Ligne_ID_Retour"),
					Cancellable: true,
				}}, f.reservations...)
			}
			http.Redirect(w, r, "/index.aspx?Action=Reservation", http.StatusFound)
			return
		}

	case r.URL.Path == "/index.aspx" && action == "Reservation_TCT_Suppression":
		rid := r.URL.Query().Get("RID")
		if f.cancelViaForm && r.Method == http.MethodGet {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(fmt.Sprintf(`<form method="post" action="index.aspx?Action=Reservation_TCT_Suppression&RID=%s"><input type="hidden" name="Formulaire" value="1"><input type="submit" value="Confirmer"></form>`, rid)))
			return
		}
		for i := range f.reservations {
			if f.reservations[i].ID == rid {
				f.reservations[i].Status = "cancelled"
				f.reservations[i].StatusLabel = "Annulé"
				f.reservations[i].Cancellable = false
			}
		}
		http.Redirect(w, r, "/index.aspx?Action=Reservation", http.StatusFound)

	case r.URL.Path == "/index.aspx" && action == "Mon_Taxi":
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`<div class="Boite_Entete">Suivre mon véhicule</div>`))

	case r.URL.Path == "/js/Mon_Taxi_Carte_Dynamique.aspx":
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`bolRefresh=true;Ajoute_Vehicule('42', 45.5123, -73.7654);document.getElementById('spnMessage').innerHTML = 'Véhicule en approche';`))

	default:
		http.NotFound(w, r)
	}
}

func slotTimeForID(id string) string {
	switch id {
	case "5001":
		return "08:45"
	case "5002":
		return "08:55"
	case "5003":
		return "09:05"
	case "6001":
		return "17:15"
	case "6002":
		return "17:25"
	default:
		return "00:00"
	}
}

func (f *fakeSTMServer) renderBookingForm(adp, ads, lid string) string {
	retLID := "102"
	if lid == "102" {
		retLID = "101"
	}
	return fmt.Sprintf(`<!DOCTYPE html><html><body>
<form method="post" action="" name="Form_Heure" id="Form_Heure">
  <div><div class="col-md-3"><b>Départ:</b></div><div class="col-md-9">Arrêt #%s - Stop %s</div></div>
  <div><div class="col-md-3"><b>Destination:</b></div><div class="col-md-9">Arrêt #%s - Stop %s</div></div>
  <div class="liste-container">
    <div style="" class="item colonne_3_tier Ligne_Bas">
      <div class="col-md-4 Tag_Jour_Reservation">Mercredi 30 décembre</div>
      <div class="col-md-4">
        <select name="comboAller_0">
          <option value="">Heure de départ</option>
          <option value="5001">08:45</option>
          <option value="5002">08:55</option>
          <option value="5003">09:05</option>
          <option value="6001">17:15</option>
          <option value="6002">17:25</option>
        </select>
      </div>
      <div class="col-md-4">
        <select name="comboRetour_0">
          <option value="">Heure de retour</option>
          <option value="6001">17:15</option>
          <option value="6002">17:25</option>
        </select>
      </div>
    </div>
  </div>
  <input type="hidden" name="TXT_Arret_Depart" value="%s" />
  <input type="hidden" name="TXT_Arret_Destination" value="%s" />
  <input type="hidden" name="TXT_Ligne_ID_Destination" value="%s" />
  <input type="hidden" name="TXT_Ligne_ID_Retour" value="%s" />
  <input type="hidden" name="Formulaire" value="1" />
  <input type="checkbox" CHECKED value="ON" name="caseCourriel" />
</form></body></html>`, adp, adp, ads, ads, adp, ads, lid, retLID)
}

func (f *fakeSTMServer) renderReservations() string {
	var b strings.Builder
	b.WriteString(`<div id="divContenu_TCT">`)
	for _, r := range f.reservations {
		divName := ""
		if r.Status == "cancelled" {
			divName = "divAnnulation_TCT"
		}
		cancelHTML := ""
		if r.Cancellable {
			cancelHTML = fmt.Sprintf(`<a href="index.aspx?Action=Reservation_TCT_Suppression&RID=%s"><button>Annuler</button></a>`, r.ID)
		}
		fmt.Fprintf(&b, `
<div name="%s" class="Pad_10 Coin_Rond colonne_Full_Pas_Padding Texte_Moyen">
  <div class="Texte_Petit Coin_Rond" style="max-width:100px;">%s</div>
  <div><b>Mercredi 30 décembre 2026 @ %s</b></div>
  <div id="divBooking_%s" style="display:none;"><div>Réservation # <b>%s</b></div></div>
  <div class="Gauche Description_Reservation">%s</div>
  <div class="Gauche Description_Reservation">%s</div>
  <a href="index.aspx?Action=Reservation_TCT_Choisir_Heure&ADP=%s&ADS=%s&LID=%s"><button>Reprendre</button></a>
  %s
</div>`, divName, r.StatusLabel, r.Time, r.ID, r.ID, r.Departure, r.Destination, r.ADP, r.ADS, r.LID, cancelHTML)
	}
	b.WriteString(`</div>`)
	return b.String()
}

func newTestClient(t *testing.T, baseURL string) (*Client, *config.Config) {
	t.Helper()
	loc, _ := time.LoadLocation("America/Toronto")
	cfg := &config.Config{
		Email:             "rider@example.com",
		Password:          "secret-pass",
		BaseURL:           baseURL,
		Timezone:          "America/Toronto",
		Location:          loc,
		MorningCutoff:     "12:00",
		MorningCutoffMins: 720,
		Morning:           config.Route{ADP: "10001", ADS: "10002", LID: "101", Label: "Morning"},
		Evening:           config.Route{ADP: "10002", ADS: "10001", LID: "102", Label: "Evening"},
	}
	client, err := NewClient(cfg)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	client.nowFunc = func() time.Time {
		return time.Date(2026, 12, 30, 8, 0, 0, 0, loc)
	}
	return client, cfg
}

func TestClientBookRescheduleCancelAndReauth(t *testing.T) {
	fake := newFakeSTMServer(t)
	client, cfg := newTestClient(t, fake.server.URL)
	ctx := context.Background()

	// Book a round trip (morning outbound + evening return).
	booked, err := client.Book(ctx, BookRequest{
		Route:      cfg.Morning,
		Date:       "2026-12-30",
		Time:       "08:55",
		ReturnTime: "17:15",
		SendEmail:  true,
	})
	if err != nil {
		t.Fatalf("Book round trip: %v", err)
	}
	if booked.Reservation == nil || booked.Reservation.Time != "08:55" {
		t.Fatalf("expected outbound reservation at 08:55, got %+v", booked.Reservation)
	}
	if booked.ReturnReservation == nil || booked.ReturnReservation.Time != "17:15" {
		t.Fatalf("expected return reservation at 17:15, got %+v", booked.ReturnReservation)
	}

	// Simulate session expiry and confirm automatic re-authentication works seamlessly.
	fake.mu.Lock()
	fake.expireNextAction = true
	fake.mu.Unlock()

	list, err := client.ListReservations(ctx)
	if err != nil {
		t.Fatalf("ListReservations after expiry: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("expected 2 reservations, got %d", len(list))
	}
	if fake.loginCount < 2 {
		t.Errorf("expected re-login count >= 2, got %d", fake.loginCount)
	}

	// Reschedule the 08:55 morning booking to 08:45.
	resched, err := client.Reschedule(ctx, booked.Reservation.ID, "2026-12-30", "08:45", "auto", true)
	if err != nil {
		t.Fatalf("Reschedule: %v", err)
	}
	if resched.NewBooking.Reservation == nil || resched.NewBooking.Reservation.Time != "08:45" {
		t.Fatalf("expected rescheduled booking at 08:45, got %+v", resched.NewBooking)
	}
	if resched.CancelledReservation == nil || resched.CancelledReservation.Status != "cancelled" {
		t.Fatalf("expected old booking cancelled, got %+v", resched.CancelledReservation)
	}

	// Cancel the return booking when STM renders an intermediate POST confirmation form.
	fake.mu.Lock()
	fake.cancelViaForm = true
	fake.mu.Unlock()

	cancelled, err := client.CancelReservation(ctx, booked.ReturnReservation.ID)
	if err != nil {
		t.Fatalf("CancelReservation via confirmation form: %v", err)
	}
	if cancelled.Status != "cancelled" {
		t.Errorf("expected cancelled status, got %q", cancelled.Status)
	}

	// Track live taxi endpoint.
	track, err := client.TrackTaxi(ctx)
	if err != nil {
		t.Fatalf("TrackTaxi: %v", err)
	}
	if !track.Refreshing || len(track.Vehicles) != 1 || track.Vehicles[0].ID != "42" {
		t.Errorf("unexpected track status: %+v", track)
	}
}

func TestClientBookUnavailableSlotReturnsNearest(t *testing.T) {
	fake := newFakeSTMServer(t)
	client, cfg := newTestClient(t, fake.server.URL)

	_, err := client.Book(context.Background(), BookRequest{
		Route: cfg.Morning,
		Date:  "2026-12-30",
		Time:  "08:50",
	})
	if err == nil {
		t.Fatal("expected error for unavailable slot 08:50")
	}
	if !strings.Contains(err.Error(), "08:45") || !strings.Contains(err.Error(), "08:55") {
		t.Errorf("expected nearest slots in error message, got: %v", err)
	}
}
