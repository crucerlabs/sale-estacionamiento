package estacionamiento

import (
	"embed"
	"errors"
	"html/template"
	"net/http"

	"github.com/google/uuid"

	"modulo/kit/sale"
)

//go:embed screens
var files embed.FS

var pages = template.Must(template.New("").Funcs(template.FuncMap{"pesos": pesos}).ParseFS(files, "screens/*.html"))

// Routes da a cada pantalla de la ficha sus propias rutas: qué ve y qué puede cada una, en kit/contract/screens.md.
func (s *Service) Routes(mux *http.ServeMux) {
	// customer: el conductor o el pensionado ven cuánto deben y pagan.
	mux.HandleFunc("GET /{$}", s.showCustomer)
	mux.HandleFunc("GET /tickets/{number}", s.sale.AsCustomer(s.log, func(w http.ResponseWriter, r *http.Request, c sale.Customer) {
		s.replyTicket(w, r, c.InstallID)
	}))
	mux.HandleFunc("GET /pensions/{number}", s.sale.AsCustomer(s.log, func(w http.ResponseWriter, r *http.Request, c sale.Customer) {
		s.replyPension(w, r, c.InstallID)
	}))
	mux.HandleFunc("POST /proposals", s.sale.AsCustomer(s.log, func(w http.ResponseWriter, r *http.Request, c sale.Customer) {
		s.propose(w, r, sale.CustomerScreen, c.InstallID)
	}))
	// team: la caseta registra entradas y salidas y cobra.
	mux.HandleFunc("GET /team", func(w http.ResponseWriter, _ *http.Request) {
		sale.Render(w, s.log, pages, "team.html", s.origins.Team, nil)
	})
	mux.HandleFunc("POST /team/entries", s.sale.AsTeam(s.log, s.enter))
	mux.HandleFunc("POST /team/exits", s.sale.AsTeam(s.log, s.exit))
	mux.HandleFunc("GET /team/tickets", s.sale.AsTeam(s.log, s.boothInside))
	mux.HandleFunc("GET /team/tickets/{number}", s.sale.AsTeam(s.log, func(w http.ResponseWriter, r *http.Request, t sale.Team) {
		s.replyTicket(w, r, t.InstallID)
	}))
	mux.HandleFunc("GET /team/pensions/{number}", s.sale.AsTeam(s.log, func(w http.ResponseWriter, r *http.Request, t sale.Team) {
		s.replyPension(w, r, t.InstallID)
	}))
	mux.HandleFunc("POST /team/proposals", s.sale.AsTeam(s.log, func(w http.ResponseWriter, r *http.Request, t sale.Team) {
		s.propose(w, r, sale.TeamScreen, t.InstallID)
	}))
	// merchant: el dueño pone la tarifa, da de alta pensiones y ve su corte.
	mux.HandleFunc("GET /settings", func(w http.ResponseWriter, _ *http.Request) {
		sale.Render(w, s.log, pages, "settings.html", s.origins.Merchant, nil)
	})
	mux.HandleFunc("GET /settings/tariff", s.sale.AsMerchant(s.log, s.readTariff))
	mux.HandleFunc("PUT /settings/tariff", s.sale.AsMerchant(s.log, s.saveTariff))
	mux.HandleFunc("GET /settings/day", s.sale.AsMerchant(s.log, s.readDay))
	mux.HandleFunc("POST /settings/closes", s.sale.AsMerchant(s.log, s.closeTicket))
	mux.HandleFunc("GET /settings/pensions", s.sale.AsMerchant(s.log, s.listPensions))
	mux.HandleFunc("POST /settings/pensions", s.sale.AsMerchant(s.log, s.addPension))
	mux.HandleFunc("PUT /settings/pensions/{id}", s.sale.AsMerchant(s.log, s.changePension))
	mux.HandleFunc("DELETE /settings/pensions/{id}", s.sale.AsMerchant(s.log, s.removePension))
	mux.HandleFunc("GET /{file}", func(w http.ResponseWriter, r *http.Request) {
		switch name := r.PathValue("file"); name {
		case "customer.js", "team.js", "settings.js", "parking.js", "parking.css":
			http.ServeFileFS(w, r, files, "screens/"+name)
		default:
			http.NotFound(w, r)
		}
	})
}

// showCustomer enseña la tarifa antes de pagar: es pública, así que basta el install_id de la dirección.
func (s *Service) showCustomer(w http.ResponseWriter, r *http.Request) {
	install, err := sale.InstallID(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	tariff, err := s.Tariff(r.Context(), install)
	if err != nil {
		s.log.Error("abrir la pantalla del conductor", "error", err)
		http.Error(w, "No pudimos abrir esta pantalla.", http.StatusInternalServerError)
		return
	}
	sale.Render(w, s.log, pages, "customer.html", s.origins.Customer, map[string]any{"Tariff": tariff})
}

func (s *Service) replyTicket(w http.ResponseWriter, r *http.Request, install uuid.UUID) {
	ticket, err := s.Find(r.Context(), install, r.PathValue("number"))
	if err != nil {
		s.replyError(w, err)
		return
	}
	sale.Reply(w, http.StatusOK, ticket)
}

func (s *Service) replyPension(w http.ResponseWriter, r *http.Request, install uuid.UUID) {
	pension, err := s.FindPension(r.Context(), install, r.PathValue("number"))
	if err != nil {
		s.replyError(w, err)
		return
	}
	sale.Reply(w, http.StatusOK, pension)
}

func (s *Service) propose(w http.ResponseWriter, r *http.Request, screen sale.Screen, install uuid.UUID) {
	var charge Charge
	if !sale.ReadJSON(w, r, &charge) {
		return
	}
	proposal, err := s.Propose(r.Context(), screen, sale.Pass(r), install, charge)
	if _, _, ok := known(err); ok {
		s.replyError(w, err)
		return
	}
	sale.ReplyProposal(w, s.log, proposal, err)
}

type numbered struct {
	Number string `json:"number"`
}

func (s *Service) enter(w http.ResponseWriter, r *http.Request, team sale.Team) {
	var in numbered
	if !sale.ReadJSON(w, r, &in) {
		return
	}
	ticket, err := s.Enter(r.Context(), team, in.Number)
	if err != nil {
		s.replyError(w, err)
		return
	}
	sale.Reply(w, http.StatusCreated, ticket)
}

func (s *Service) exit(w http.ResponseWriter, r *http.Request, team sale.Team) {
	var in numbered
	if !sale.ReadJSON(w, r, &in) {
		return
	}
	ticket, err := s.Exit(r.Context(), team, in.Number)
	if errors.Is(err, ErrStillOwes) {
		sale.ReplyError(w, http.StatusConflict, "Se pasó del tiempo para salir: ahora debe "+pesos(ticket.DueCents)+".")
		return
	}
	if err != nil {
		s.replyError(w, err)
		return
	}
	sale.Reply(w, http.StatusOK, ticket)
}

// boothInside son solo los que entraron por esta caseta: el equipo no ve lo de todo el comercio.
func (s *Service) boothInside(w http.ResponseWriter, r *http.Request, team sale.Team) {
	tickets, err := s.Inside(r.Context(), team.InstallID, &team.Point.ID)
	if err != nil {
		s.replyError(w, err)
		return
	}
	sale.Reply(w, http.StatusOK, map[string]any{"tickets": tickets})
}

func (s *Service) readTariff(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	tariff, err := s.Tariff(r.Context(), merchant.InstallID)
	if err != nil {
		s.replyError(w, err)
		return
	}
	sale.Reply(w, http.StatusOK, map[string]any{"tariff": tariff, "test_amount_cents": merchant.TestAmountCents})
}

func (s *Service) saveTariff(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	var tariff Tariff
	if !sale.ReadJSON(w, r, &tariff) {
		return
	}
	if err := s.SetTariff(r.Context(), merchant.InstallID, tariff); err != nil {
		s.replyError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) readDay(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	day, err := s.Today(r.Context(), merchant.InstallID)
	if err != nil {
		s.replyError(w, err)
		return
	}
	inside, err := s.Inside(r.Context(), merchant.InstallID, nil)
	if err != nil {
		s.replyError(w, err)
		return
	}
	sale.Reply(w, http.StatusOK, map[string]any{"day": day, "inside": inside})
}

func (s *Service) closeTicket(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	var in numbered
	if !sale.ReadJSON(w, r, &in) {
		return
	}
	if err := s.Close(r.Context(), merchant.InstallID, in.Number); err != nil {
		s.replyError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) listPensions(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	pensions, err := s.Pensions(r.Context(), merchant.InstallID)
	if err != nil {
		s.replyError(w, err)
		return
	}
	sale.Reply(w, http.StatusOK, map[string]any{"pensions": pensions})
}

type pensionInput struct {
	Number       string `json:"number"`
	MonthlyCents int64  `json:"monthly_cents"`
}

func (s *Service) addPension(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	var in pensionInput
	if !sale.ReadJSON(w, r, &in) {
		return
	}
	pension, err := s.AddPension(r.Context(), merchant.InstallID, in.Number, in.MonthlyCents)
	if err != nil {
		s.replyError(w, err)
		return
	}
	sale.Reply(w, http.StatusCreated, pension)
}

func (s *Service) changePension(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.replyError(w, ErrUnknownPension)
		return
	}
	var in pensionInput
	if !sale.ReadJSON(w, r, &in) {
		return
	}
	if err := s.SetPensionFee(r.Context(), merchant.InstallID, id, in.MonthlyCents); err != nil {
		s.replyError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) removePension(w http.ResponseWriter, r *http.Request, merchant sale.Merchant) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.replyError(w, ErrUnknownPension)
		return
	}
	if err := s.RemovePension(r.Context(), merchant.InstallID, id); err != nil {
		s.replyError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

var messages = []struct {
	err     error
	status  int
	message string
}{
	{ErrInvalidNumber, http.StatusBadRequest, "Escribe un número de 1 a 20 letras o números, sin espacios."},
	{ErrNotInside, http.StatusNotFound, "No hay un carro dentro con ese boleto. Revisa el número."},
	{ErrAlreadyInside, http.StatusConflict, "Ese boleto ya está dentro. Revisa el número; si ese carro ya se fue, el dueño lo cierra en su panel."},
	{ErrNothingDue, http.StatusBadRequest, "No hay nada que cobrar: ya se puede salir."},
	{ErrLostPaid, http.StatusConflict, "El boleto perdido ya se cobró."},
	{ErrUnknownKind, http.StatusBadRequest, "No entendimos qué quieres pagar."},
	{ErrUnknownPension, http.StatusNotFound, "No hay una pensión con ese número. Revisa el número."},
	{ErrRepeatedPension, http.StatusConflict, "Ya hay una pensión con ese número."},
	{ErrInvalidPension, http.StatusBadRequest, "Escribe una cuota de $0.01 a $10,000.00."},
	{ErrTooManyPensions, http.StatusConflict, "Llegaste al máximo de 1,000 pensiones."},
	{ErrInvalidTariff, http.StatusBadRequest, "Revisa la tarifa: montos de $0 a $10,000, fracción de 1 a 60 minutos, tolerancia de 0 a 60, tiempo para salir de 1 a 60, y un tope que no sea menor a la primera hora."},
}

// known dice si es un error que la persona puede corregir, con su status y su mensaje.
func known(err error) (status int, message string, ok bool) {
	for _, m := range messages {
		if errors.Is(err, m.err) {
			return m.status, m.message, true
		}
	}
	return 0, "", false
}

func (s *Service) replyError(w http.ResponseWriter, err error) {
	if status, message, ok := known(err); ok {
		sale.ReplyError(w, status, message)
		return
	}
	s.log.Error("estacionamiento", "error", err)
	sale.ReplyError(w, http.StatusInternalServerError, "Algo falló. Intenta otra vez.")
}
