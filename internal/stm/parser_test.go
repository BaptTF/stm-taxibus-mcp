package stm

import (
	"testing"
	"time"
)

const sampleBookingFormHTML = `<!DOCTYPE html>
<html>
<body>
<div id="divErreur" style="display:none;"><span id="spnErreur">&nbsp;</span></div>
<form method="post" action="" name="Form_Heure" id="Form_Heure">
  <div>
    <div class="col-sm-12 col-md-3"><b>&nbsp;Départ:</b></div>
    <div class="col-sm-12 col-md-9">Arrêt #10001 - Gare Exemple</div>
  </div>
  <div>
    <div class="col-sm-12 col-md-3"><b>&nbsp;Destination:</b></div>
    <div class="col-sm-12 col-md-9">Arrêt #10002 - Rue Exemple / Boulevard Test</div>
  </div>
  <select name="comboRaison" id="comboRaison">
    <option value="-1">--- Choisir ---</option>
    <option value="Work">Travail</option>
  </select>
  <div class="liste-container">
    <div style="" class="item colonne_3_tier Ligne_Bas">
      <div class="col-sm-12 col-md-4 Tag_Jour_Reservation">
        Mercredi 30 décembre
        <div style="display:none;" class="Texte_Petit" id="divCommentaire_0">Après minuit</div>
      </div>
      <div class="col-sm-12 col-md-4">
        <select name="comboAller_0" id="comboAller_0">
          <option value="">Heure de départ</option>
          <option value="5001">08:45</option>
          <option value="5002">08:55</option>
          <option value="5003">09:05</option>
        </select>
      </div>
      <div class="col-sm-12 col-md-4">
        <select name="comboRetour_0" id="comboRetour_0">
          <option value="">Heure de retour</option>
          <option value="6001">17:15</option>
          <option value="6002">17:25</option>
        </select>
        <div style="display:none;">
          <select name="comboRetour_Temp_0"><option value="">Heure de retour</option></select>
        </div>
      </div>
    </div>

    <div style="" class="item colonne_3_tier">
      <div class="col-sm-12 col-md-4 Tag_Jour_Reservation">
        <b>Vendredi 1er janvier</b>
        <br /><span class="Texte_Petit"><a href="javascript:Copier_Heure_Precedente(1);">Copier les heures du jour précédent</a></span>
      </div>
      <div class="col-sm-12 col-md-4">
        <select name="comboAller_1" id="comboAller_1">
          <option value="">---</option>
        </select>
      </div>
      <div class="col-sm-12 col-md-4">
        <select name="comboRetour_1" id="comboRetour_1">
          <option value="">---</option>
        </select>
      </div>
    </div>

    <div style="display:none;" class=" colonne_3_tier Ligne_Bas">
      <div class="col-sm-12 col-md-4 Tag_Jour_Reservation">Mercredi 6 janvier</div>
      <div class="col-sm-12 col-md-4">
        <select name="comboAller_7" id="comboAller_7">
          <option value="">Heure de départ</option>
          <option value="7001">08:45</option>
        </select>
      </div>
    </div>
  </div>
  <div>
  <input type="hidden" name="TXT_Arret_Depart" value="10001" />
  <input type="hidden" name="TXT_Arret_ID_Depart" value="555" />
  <input type="hidden" name="TXT_Arret_Destination" value="10002" />
  <input type="hidden" name="TXT_Arret_ID_Destination" value="666" />
  <input type="hidden" name="TXT_Ligne_ID_Destination" value="101" />
  <input type="hidden" name="TXT_Ligne_ID_Retour" value="102" />
  <input type="hidden" name="Formulaire" value="1" />
  <input type="hidden" name="TXT_Minute_Heure_Tombe" value="30" />
  </div>
  </div>
  <select name="comboPaiement"><option value="-1">---</option></select>
  <select name="comboInter"><option value="-1">---</option></select>
  <input type="checkbox" CHECKED value="ON" name="caseCourriel" />
  <input type="hidden" name="TXT_Equipement" value="" />
</form>
</body>
</html>`

const sampleReservationsHTML = `<!DOCTYPE html>
<html>
<body>
<div id="divContenu_TCT">
  <div name="" class="Pad_10 Coin_Rond colonne_Full_Pas_Padding Texte_Moyen" style="background-color:#e8fee8;">
    <div class="Texte_Moyen">
      <div class="Texte_Petit Coin_Rond" style="max-width:100px;background-color:#008000;">À Venir</div>
      <div class="Texte_Moyen">
        <div><b>Mercredi 30 décembre 2026 @ 08:55</b></div>
        <div id="divBooking_20261230-999999-1-A" style="display:none;">
          <div>Réservation #&nbsp;<b>20261230-999999-1-A</b></div>
          <div>Réservé le&nbsp;<b>2026-12-30 @ 08:00</b></div>
          <div>Réservé par&nbsp;<b>Web client</b></div>
        </div>
      </div>
      <div class="colonne_Full_Pas_Padding Texte_Petit">Ligne 283 direction Arrêt obligatoire -> Arrêts non-obligatoires</div>
      <div class="Texte_Petit">
        <div class="Gauche Description_Reservation">#10001 - Gare Exemple</div>
        <div class="Gauche Description_Reservation">#10002 - Rue Exemple / Boulevard Test</div>
      </div>
    </div>
    <div>
      <a href="index.aspx?Action=Reservation_TCT_Choisir_Heure&ADP=10001&ADS=10002&LID=101"><button>Reprendre ce trajet</button></a>
      <a href="index.aspx?Action=Reservation_TCT_Suppression&RID=20261230-999999-1-A"><button>Annuler la réservation</button></a>
    </div>
  </div>

  <div name="divTermine_TCT" class="Pad_10 Coin_Rond colonne_Full_Pas_Padding Texte_Moyen" style="background-color:#e6f0fc;">
    <div class="Texte_Moyen">
      <div class="Texte_Petit Coin_Rond" style="max-width:100px;background-color:#0075ab;">Terminé</div>
      <div class="Texte_Moyen">
        <div><b>Mardi 29 décembre 2026 @ 17:15</b></div>
        <div id="divBooking_20261229-999999-2-A" style="display:none;">
          <div>Réservation #&nbsp;<b>20261229-999999-2-A</b></div>
          <div>Réservé le&nbsp;<b>2026-12-29 @ 16:20</b></div>
          <div>Réservé par&nbsp;<b>Web client</b></div>
        </div>
      </div>
      <div class="colonne_Full_Pas_Padding Texte_Petit">Ligne 283 direction Arrêts non-obligatoires -> Arrêt obligatoire</div>
      <div class="Texte_Petit">
        <div class="Gauche Description_Reservation">#10002 - Rue Exemple / Boulevard Test</div>
        <div class="Gauche Description_Reservation">#10001 - Gare Exemple</div>
      </div>
    </div>
    <div>
      <a href="index.aspx?Action=Reservation_TCT_Choisir_Heure&ADP=10002&ADS=10001&LID=102"><button>Reprendre ce trajet</button></a>
    </div>
  </div>
</div>
</body>
</html>`

func TestParseBookingFormAndYearRollover(t *testing.T) {
	loc, err := time.LoadLocation("America/Toronto")
	if err != nil {
		t.Fatalf("load tz: %v", err)
	}
	now := time.Date(2026, 12, 30, 8, 0, 0, 0, loc)

	form, err := ParseBookingForm(sampleBookingFormHTML, now)
	if err != nil {
		t.Fatalf("ParseBookingForm: %v", err)
	}
	if form.ErrorMessage != "" {
		t.Errorf("expected empty ErrorMessage for hidden divErreur, got %q", form.ErrorMessage)
	}
	if form.DepartureLabel != "Arrêt #10001 - Gare Exemple" {
		t.Errorf("DepartureLabel = %q", form.DepartureLabel)
	}
	if form.DestinationLabel != "Arrêt #10002 - Rue Exemple / Boulevard Test" {
		t.Errorf("DestinationLabel = %q", form.DestinationLabel)
	}
	// Hidden day 7 must be excluded.
	if len(form.Days) != 2 {
		t.Fatalf("got %d days, want 2", len(form.Days))
	}
	if form.Days[0].Date != "2026-12-30" || len(form.Days[0].OutboundSlots) != 3 || len(form.Days[0].ReturnSlots) != 2 {
		t.Errorf("unexpected day 0: %+v", form.Days[0])
	}
	if form.Days[1].Date != "2027-01-01" || len(form.Days[1].OutboundSlots) != 0 {
		t.Errorf("unexpected year rollover day 1: %+v", form.Days[1])
	}
	if form.Defaults["TXT_Arret_ID_Depart"] != "555" ||
		form.Defaults["Formulaire"] != "1" ||
		form.Defaults["caseCourriel"] != "ON" ||
		form.Defaults["comboPaiement"] != "-1" ||
		form.Defaults["comboInter"] != "-1" {
		t.Errorf("missing expected form defaults: %+v", form.Defaults)
	}
	if _, ok := form.Defaults["TXT_Equipement"]; !ok {
		t.Errorf("expected TXT_Equipement after mismatched </div> to be parsed")
	}
}

func TestParseReservations(t *testing.T) {
	list, err := ParseReservations(sampleReservationsHTML)
	if err != nil {
		t.Fatalf("ParseReservations: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("got %d reservations, want 2", len(list))
	}

	r0 := list[0]
	if r0.ID != "20261230-999999-1-A" || r0.Status != "upcoming" || !r0.Cancellable {
		t.Errorf("unexpected r0: %+v", r0)
	}
	if r0.Date != "2026-12-30" || r0.Time != "08:55" {
		t.Errorf("r0 date/time = %s %s", r0.Date, r0.Time)
	}
	if r0.ADP != "10001" || r0.ADS != "10002" || r0.LID != "101" {
		t.Errorf("r0 route = %s/%s/%s", r0.ADP, r0.ADS, r0.LID)
	}

	r1 := list[1]
	if r1.ID != "20261229-999999-2-A" || r1.Status != "completed" || r1.Cancellable {
		t.Errorf("unexpected r1: %+v", r1)
	}
}

func TestParseTrackScript(t *testing.T) {
	script := `bolRefresh=false;document.getElementById('spnMessage').innerHTML = 'Nous ne recevons plus l\'emplacement de ce véhicule';`
	status := ParseTrackScript(script)
	if status.Refreshing {
		t.Error("expected Refreshing=false")
	}
	want := "Nous ne recevons plus l'emplacement de ce véhicule"
	if status.Message != want {
		t.Errorf("Message = %q, want %q", status.Message, want)
	}
}
