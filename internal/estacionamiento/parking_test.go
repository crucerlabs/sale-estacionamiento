package estacionamiento_test

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"modulo/internal/estacionamiento"
	"modulo/kit/sale"
	"modulo/kit/saletest"
	"modulo/migrations"
)

type module struct {
	core    *saletest.Core
	db      *pgxpool.Pool
	parking *estacionamiento.Service
	routes  *http.ServeMux
	events  http.Handler
	now     time.Time
	team    sale.Team
}

func newModule(t *testing.T) *module {
	t.Helper()
	db, core := saletest.DB(t, migrations.FS), saletest.NewCore(t)
	origins := sale.Origins{Customer: "https://sale.example", Team: "https://cobros.example", Merchant: "https://negocio.example"}
	log := slog.New(slog.DiscardHandler)
	m := &module{core: core, db: db, routes: http.NewServeMux(), now: time.Now()}
	m.parking = estacionamiento.New(db, core.Client(t, "estacionamiento"), origins, log)
	m.parking.SetClock(func() time.Time { return m.now })
	m.parking.Routes(m.routes)
	events, err := sale.Receiver(db, log, "estacionamiento", saletest.Secret, sale.Handlers{
		sale.PaymentPaid: m.parking.Settle(false), estacionamiento.PaymentClosedOutside: m.parking.Settle(true),
	})
	if err != nil {
		t.Fatal(err)
	}
	m.events = events
	m.team = sale.Team{InstallID: uuid.New(), Point: sale.Point{ID: uuid.New(), Name: "Caseta 1"}, Member: sale.Member{ID: "m1"}}
	core.SignInTeam(&m.team)
	core.OpenAsCustomer(&sale.Customer{InstallID: m.team.InstallID, Point: sale.Point{ID: uuid.New(), Name: "Salida"}})
	core.SignIn(&sale.Merchant{InstallID: m.team.InstallID})
	return m
}

var mexico, _ = time.LoadLocation("America/Mexico_City")

func clock(t time.Time) string { return t.In(mexico).Format("15:04") }

func (m *module) do(t *testing.T, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer pase")
	m.routes.ServeHTTP(w, r)
	return w
}

func decode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("respuesta ilegible %q: %v", w.Body.String(), err)
	}
	return out
}

// settle manda el evento de SALE del último cobro propuesto.
func (m *module) settle(t *testing.T, kind string) {
	t.Helper()
	sent := m.core.Proposals()
	last := sent[len(sent)-1]
	status := saletest.SendEvent(t, m.events, uuid.NewString(), kind, sale.Payment{
		InstallID: last.InstallID, PaymentID: uuid.New(), AmountCents: 1, Metadata: last.Metadata,
		Point: &sale.Point{ID: m.team.Point.ID, Name: m.team.Point.Name},
	})
	if status != http.StatusNoContent {
		t.Fatalf("el evento contestó %d", status)
	}
}

func TestLaCasetaRegistraEntradasSinRepetir(t *testing.T) {
	m := newModule(t)
	if w := m.do(t, "POST", "/team/entries", `{"number":" 0123 "}`); w.Code != http.StatusCreated {
		t.Fatalf("entrada: %d %s", w.Code, w.Body)
	}
	if w := m.do(t, "POST", "/team/entries", `{"number":"0123"}`); w.Code != http.StatusConflict {
		t.Errorf("el mismo boleto dentro dos veces: %d", w.Code)
	}
	for name, body := range map[string]string{"vacío": `{"number":""}`, "con espacios": `{"number":"01 23"}`, "larguísimo": `{"number":"` + strings.Repeat("9", 21) + `"}`} {
		if w := m.do(t, "POST", "/team/entries", body); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", name, w.Code)
		}
	}
	inside := decode[struct{ Tickets []estacionamiento.Ticket }](t, m.do(t, "GET", "/team/tickets", ""))
	if len(inside.Tickets) != 1 || inside.Tickets[0].Number != "0123" || inside.Tickets[0].EnteredLabel != clock(m.now) {
		t.Errorf("dentro: %+v", inside.Tickets)
	}
}

func TestLaCasetaSoloVeLoQueEntroPorElla(t *testing.T) {
	m := newModule(t)
	m.do(t, "POST", "/team/entries", `{"number":"A1"}`)
	other := m.team
	other.Point = sale.Point{ID: uuid.New(), Name: "Caseta 2"}
	m.core.SignInTeam(&other)
	inside := decode[struct{ Tickets []estacionamiento.Ticket }](t, m.do(t, "GET", "/team/tickets", ""))
	if len(inside.Tickets) != 0 {
		t.Errorf("la caseta 2 ve lo de la caseta 1: %+v", inside.Tickets)
	}
	if w := m.do(t, "GET", "/team/tickets/A1", ""); w.Code != http.StatusOK {
		t.Errorf("por número sí lo encuentra, para cobrar la salida: %d", w.Code)
	}
}

func TestOtroComercioNoVeNiCobraTusBoletos(t *testing.T) {
	m := newModule(t)
	m.do(t, "POST", "/team/entries", `{"number":"0123"}`)
	stranger := sale.Customer{InstallID: uuid.New()}
	m.core.OpenAsCustomer(&stranger)
	if w := m.do(t, "GET", "/tickets/0123", ""); w.Code != http.StatusNotFound {
		t.Errorf("otro comercio ve el boleto: %d", w.Code)
	}
	if w := m.do(t, "POST", "/proposals", `{"kind":"ticket","number":"0123","install_id":"`+m.team.InstallID.String()+`"}`); w.Code != http.StatusNotFound {
		t.Errorf("otro comercio lo cobra con el install_id del cuerpo: %d", w.Code)
	}
	m.core.SignIn(&sale.Merchant{InstallID: uuid.New()})
	day := decode[struct{ Inside []estacionamiento.Ticket }](t, m.do(t, "GET", "/settings/day", ""))
	if len(day.Inside) != 0 {
		t.Errorf("otro dueño ve los boletos: %+v", day.Inside)
	}
}

func TestSinPaseNoHayNadaPrivado(t *testing.T) {
	m := newModule(t)
	m.core.SignInTeam(nil)
	m.core.OpenAsCustomer(nil)
	m.core.SignIn(nil)
	for _, route := range []string{"POST /team/entries", "GET /team/tickets", "GET /tickets/1", "GET /pensions/1", "POST /proposals", "GET /settings/day", "PUT /settings/tariff", "POST /settings/pensions"} {
		method, path, _ := strings.Cut(route, " ")
		if w := m.do(t, method, path, `{"number":"1"}`); w.Code != http.StatusUnauthorized {
			t.Errorf("%s sin pase: %d", route, w.Code)
		}
	}
}

func TestElConductorPagaLoQueCalculaElServidorYSale(t *testing.T) {
	m := newModule(t)
	base := m.now
	m.now = base.Add(-2*time.Hour - 15*time.Minute)
	m.do(t, "POST", "/team/entries", `{"number":"0123"}`)
	m.now = base

	if w := m.do(t, "POST", "/proposals", `{"kind":"ticket","number":"0123","lost":true}`); w.Code != http.StatusCreated {
		t.Fatalf("propuesta: %d %s", w.Code, w.Body)
	}
	proposed := m.core.Proposals()[0]
	if proposed.AmountCents != 3000+5*800 || proposed.Concept != "Boleto 0123 · 2 h 15 min" || proposed.Screen != sale.CustomerScreen {
		t.Errorf("propuso %+v; quien paga no puede marcar el boleto como perdido", proposed)
	}
	if w := m.do(t, "POST", "/team/exits", `{"number":"0123"}`); w.Code != http.StatusConflict {
		t.Errorf("salió sin pagar: %d", w.Code)
	}

	paidAt := time.Now()
	m.settle(t, sale.PaymentPaid)
	m.now = paidAt.Add(10 * time.Minute)
	ticket := decode[estacionamiento.Ticket](t, m.do(t, "GET", "/tickets/0123", ""))
	if exitBy := clock(paidAt.Add(15 * time.Minute)); ticket.DueCents != 0 || (ticket.ExitByLabel != exitBy && ticket.ExitByLabel != clock(paidAt.Add(16*time.Minute))) {
		t.Errorf("después de pagar: %+v", ticket)
	}
	if w := m.do(t, "POST", "/proposals", `{"kind":"ticket","number":"0123"}`); w.Code != http.StatusBadRequest {
		t.Errorf("propuso un boleto que ya no debe: %d", w.Code)
	}
	if w := m.do(t, "POST", "/team/exits", `{"number":"0123"}`); w.Code != http.StatusOK {
		t.Fatalf("salida: %d %s", w.Code, w.Body)
	}
	if w := m.do(t, "GET", "/tickets/0123", ""); w.Code != http.StatusNotFound {
		t.Errorf("sigue dentro después de salir: %d", w.Code)
	}
	if w := m.do(t, "POST", "/team/entries", `{"number":"0123"}`); w.Code != http.StatusCreated {
		t.Errorf("el boleto no se puede volver a usar: %d", w.Code)
	}
}

func TestLaCasetaCobraBoletoPerdidoYEnEfectivo(t *testing.T) {
	m := newModule(t)
	base := m.now
	m.now = base.Add(-30 * time.Minute)
	m.do(t, "POST", "/team/entries", `{"number":"77"}`)
	m.now = base
	if w := m.do(t, "POST", "/team/proposals", `{"kind":"ticket","number":"77","lost":true}`); w.Code != http.StatusCreated {
		t.Fatalf("propuesta: %d %s", w.Code, w.Body)
	}
	if proposed := m.core.Proposals()[0]; proposed.AmountCents != 3000+20000 || proposed.Concept != "Boleto 77 · perdido" || proposed.Screen != sale.TeamScreen {
		t.Errorf("propuso %+v", proposed)
	}
	m.settle(t, estacionamiento.PaymentClosedOutside)
	m.settle(t, estacionamiento.PaymentClosedOutside) // Otro evento con el mismo cobro no suma dos veces.

	m.now = base.Add(time.Hour)
	ticket := decode[estacionamiento.Ticket](t, m.do(t, "GET", "/team/tickets/77", ""))
	if ticket.DueCents != 2*800 {
		t.Errorf("se quedó una hora más: debe %d; el boleto perdido no paga tiempo", ticket.DueCents)
	}
	day := decode[struct{ Day estacionamiento.Day }](t, m.do(t, "GET", "/settings/day", ""))
	if day.Day.OutsideCents != 23000 || day.Day.CodiCents != 0 || len(day.Day.Booths) != 1 || day.Day.Booths[0].Name != "Caseta 1" {
		t.Errorf("corte: %+v", day.Day)
	}
}

func TestElDuenoPoneSuTarifa(t *testing.T) {
	m := newModule(t)
	tariff := estacionamiento.Tariff{FirstHourCents: 2000, FractionMinutes: 30, FractionCents: 1000, ExitMinutes: 10, LostTicketCents: 15000}
	body, _ := json.Marshal(tariff)
	if w := m.do(t, "PUT", "/settings/tariff", string(body)); w.Code != http.StatusNoContent {
		t.Fatalf("guardar: %d %s", w.Code, w.Body)
	}
	if w := m.do(t, "PUT", "/settings/tariff", `{"fraction_minutes":0}`); w.Code != http.StatusBadRequest {
		t.Errorf("tarifa inválida: %d", w.Code)
	}
	got := decode[struct{ Tariff estacionamiento.Tariff }](t, m.do(t, "GET", "/settings/tariff", ""))
	if got.Tariff != tariff {
		t.Errorf("leyó %+v", got.Tariff)
	}
	page := httptest.NewRecorder()
	m.routes.ServeHTTP(page, httptest.NewRequest("GET", "/?install_id="+m.team.InstallID.String(), nil))
	if !strings.Contains(page.Body.String(), "Primera hora: $20.00") || !strings.Contains(page.Body.String(), "Boleto perdido: $150.00") {
		t.Errorf("quien paga no ve la tarifa antes de pagar: %s", page.Body)
	}
}

func TestLaPensionSePagaPorMes(t *testing.T) {
	m := newModule(t)
	w := m.do(t, "POST", "/settings/pensions", `{"number":"p12","monthly_cents":120000}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("alta: %d %s", w.Code, w.Body)
	}
	pension := decode[estacionamiento.Pension](t, w)
	if w := m.do(t, "POST", "/settings/pensions", `{"number":"P12","monthly_cents":1}`); w.Code != http.StatusConflict {
		t.Errorf("número repetido: %d", w.Code)
	}

	for range 2 {
		if w := m.do(t, "POST", "/proposals", `{"kind":"pension","number":"P12"}`); w.Code != http.StatusCreated {
			t.Fatalf("propuesta: %d %s", w.Code, w.Body)
		}
		m.settle(t, sale.PaymentPaid)
	}
	if proposed := m.core.Proposals()[0]; proposed.AmountCents != 120000 || proposed.Concept != "Pensión P12 · 1 mes" {
		t.Errorf("propuso %+v", proposed)
	}
	got := decode[estacionamiento.Pension](t, m.do(t, "GET", "/pensions/P12", ""))
	twoMonths := time.Now().In(mexico).AddDate(0, 2, 0).Format(time.DateOnly)
	if got.PaidThrough != twoMonths || !got.Current {
		t.Errorf("dos meses pagados hoy llegan al %s: %+v", twoMonths, got)
	}

	m.now = time.Now().AddDate(0, 2, 2)
	if got := decode[estacionamiento.Pension](t, m.do(t, "GET", "/team/pensions/P12", "")); got.Current {
		t.Errorf("sigue al corriente después de vencer: %+v", got)
	}
	if w := m.do(t, "PUT", "/settings/pensions/"+pension.ID.String(), `{"monthly_cents":150000}`); w.Code != http.StatusNoContent {
		t.Errorf("cambiar cuota: %d", w.Code)
	}
	m.core.SignIn(&sale.Merchant{InstallID: uuid.New()})
	if w := m.do(t, "DELETE", "/settings/pensions/"+pension.ID.String(), ""); w.Code != http.StatusNotFound {
		t.Errorf("otro dueño la da de baja: %d", w.Code)
	}
}

func TestUnEventoAjenoNoCambiaNada(t *testing.T) {
	m := newModule(t)
	m.do(t, "POST", "/team/entries", `{"number":"5"}`)
	m.now = m.now.Add(time.Hour)
	m.do(t, "POST", "/proposals", `{"kind":"ticket","number":"5"}`)
	charge := m.core.Proposals()[0].Metadata
	for name, data := range map[string]sale.Payment{
		"de otro comercio": {InstallID: uuid.New(), PaymentID: uuid.New(), Metadata: charge},
		"sin cobro":        {InstallID: m.team.InstallID, PaymentID: uuid.New(), Metadata: map[string]string{}},
	} {
		if status := saletest.SendEvent(t, m.events, uuid.NewString(), sale.PaymentPaid, data); status != http.StatusNoContent {
			t.Errorf("%s: %d", name, status)
		}
	}
	if ticket := decode[estacionamiento.Ticket](t, m.do(t, "GET", "/tickets/5", "")); ticket.DueCents == 0 {
		t.Errorf("un evento ajeno saldó el boleto")
	}
}

func TestSiSePagaDosVecesElDuenoSabeCuantoDevolver(t *testing.T) {
	m := newModule(t)
	base := m.now
	m.now = base.Add(-90 * time.Minute)
	m.do(t, "POST", "/team/entries", `{"number":"9"}`)
	m.now = base
	// El conductor propone desde su celular y la caseta al mismo tiempo; los dos pagan.
	m.do(t, "POST", "/proposals", `{"kind":"ticket","number":"9"}`)
	m.do(t, "POST", "/team/proposals", `{"kind":"ticket","number":"9"}`)
	sent := m.core.Proposals()
	for _, proposal := range sent {
		if status := saletest.SendEvent(t, m.events, uuid.NewString(), sale.PaymentPaid, sale.Payment{
			InstallID: proposal.InstallID, PaymentID: uuid.New(), Metadata: proposal.Metadata,
		}); status != http.StatusNoContent {
			t.Fatalf("evento: %d", status)
		}
	}
	day := decode[struct{ Day estacionamiento.Day }](t, m.do(t, "GET", "/settings/day", ""))
	if day.Day.CodiCents != 2*sent[0].AmountCents || day.Day.RepeatedCents != sent[0].AmountCents {
		t.Errorf("corte: %+v; esperaba %d por devolver", day.Day, sent[0].AmountCents)
	}

	// Un cobro posterior por quedarse más tiempo no es repetido.
	m.now = base.Add(time.Hour)
	m.do(t, "POST", "/team/proposals", `{"kind":"ticket","number":"9"}`)
	m.settle(t, sale.PaymentPaid)
	day = decode[struct{ Day estacionamiento.Day }](t, m.do(t, "GET", "/settings/day", ""))
	if day.Day.RepeatedCents != sent[0].AmountCents {
		t.Errorf("contó como repetido el cobro por quedarse más: %+v", day.Day)
	}
}

func TestElBoletoPerdidoSeCobraUnaVez(t *testing.T) {
	m := newModule(t)
	m.do(t, "POST", "/team/entries", `{"number":"8"}`)
	m.do(t, "POST", "/team/proposals", `{"kind":"ticket","number":"8","lost":true}`)
	m.settle(t, sale.PaymentPaid)
	if w := m.do(t, "POST", "/team/proposals", `{"kind":"ticket","number":"8","lost":true}`); w.Code != http.StatusConflict {
		t.Errorf("cobró el boleto perdido otra vez: %d", w.Code)
	}
}

func TestSoloElDuenoCierraUnBoletoSinCobrar(t *testing.T) {
	m := newModule(t)
	m.do(t, "POST", "/team/entries", `{"number":"7"}`)
	m.now = m.now.Add(30 * time.Hour)
	if w := m.do(t, "POST", "/team/entries", `{"number":"7"}`); w.Code != http.StatusConflict {
		t.Fatalf("el número sigue ocupado: %d", w.Code)
	}
	owner := sale.Merchant{InstallID: uuid.New()}
	m.core.SignIn(&owner)
	if w := m.do(t, "POST", "/settings/closes", `{"number":"7"}`); w.Code != http.StatusNotFound {
		t.Errorf("otro dueño cerró el boleto: %d", w.Code)
	}
	m.core.SignIn(&sale.Merchant{InstallID: m.team.InstallID})
	if w := m.do(t, "POST", "/settings/closes", `{"number":"7"}`); w.Code != http.StatusNoContent {
		t.Fatalf("cerrar: %d %s", w.Code, w.Body)
	}
	if w := m.do(t, "POST", "/team/entries", `{"number":"7"}`); w.Code != http.StatusCreated {
		t.Errorf("el número no se liberó: %d", w.Code)
	}
}

func TestDosCobrosAbiertosDeDistintoMontoSeVenRepetidos(t *testing.T) {
	m := newModule(t)
	base := m.now
	m.now = base.Add(-30 * time.Minute)
	m.do(t, "POST", "/team/entries", `{"number":"6"}`)
	m.now = base
	m.do(t, "POST", "/proposals", `{"kind":"ticket","number":"6"}`)
	// La caseta propone 20 minutos después, cuando el primer cobro todavía no se paga.
	m.now = base.Add(50 * time.Minute)
	m.do(t, "POST", "/team/proposals", `{"kind":"ticket","number":"6"}`)
	sent := m.core.Proposals()
	for _, proposal := range sent {
		saletest.SendEvent(t, m.events, uuid.NewString(), sale.PaymentPaid, sale.Payment{
			InstallID: proposal.InstallID, PaymentID: uuid.New(), Metadata: proposal.Metadata,
		})
	}
	day := decode[struct{ Day estacionamiento.Day }](t, m.do(t, "GET", "/settings/day", ""))
	if day.Day.RepeatedCents != sent[0].AmountCents {
		t.Errorf("pagó %d y %d por lo mismo; repetido %d, esperaba %d", sent[0].AmountCents, sent[1].AmountCents, day.Day.RepeatedCents, sent[0].AmountCents)
	}
}
