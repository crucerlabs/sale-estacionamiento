import { find, pensionStatus } from "./parking.js";
import { attempt, call, pesos, propose, ready } from "./ui/sale.js";

const sections = document.querySelectorAll("[data-tab]");
const numberOf = (form) => encodeURIComponent(form.elements.number.value.trim());
const proposeTeam = (charge) => propose("team/proposals", charge);

function show(tab) {
  for (const section of sections) section.hidden = section.dataset.tab !== tab;
  find("#problem").hidden = true;
  if (tab === "inside") attempt(loadInside);
  find(`#${tab} input`)?.focus();
}
for (const input of document.querySelectorAll("[name=tab]")) {
  input.addEventListener("change", () => show(input.value));
}

const entry = find("#entry");
entry.addEventListener("submit", (event) => {
  event.preventDefault();
  find("#entered").hidden = true;
  attempt(async () => {
    const ticket = await call("POST", "team/entries", { number: entry.elements.number.value });
    find("#entered").textContent = `Boleto ${ticket.number} entró a las ${ticket.entered_label}.`;
    find("#entered").hidden = false;
    entry.reset();
  }).then(() => entry.elements.number.focus());
});

const exit = find("#exit");
let leaving = null;

function showExit(ticket) {
  leaving = ticket;
  find("#exit-detail").textContent =
    `Boleto ${ticket.number}: entró a las ${ticket.entered_label} · ${ticket.stay_label}`;
  const owes = ticket.due_cents > 0;
  const status = find("#exit-status");
  status.className = owes ? "big" : "ok";
  status.textContent = owes ? `Debe ${pesos(ticket.due_cents)}` : "Puede salir";
  find("#charge").hidden = !owes;
  find("#charge").textContent = `Cobrar ${pesos(ticket.due_cents)}`;
  find("#let-out").hidden = owes;
  find("#exit-result").hidden = false;
}

const lookUp = async (number) =>
  showExit(await call("GET", `team/tickets/${encodeURIComponent(number)}`));

exit.addEventListener("submit", (event) => {
  event.preventDefault();
  find("#exited").hidden = true;
  find("#exit-result").hidden = true;
  attempt(() => lookUp(exit.elements.number.value.trim()));
});
find("#charge").addEventListener("click", () =>
  attempt(() => proposeTeam({ kind: "ticket", number: leaving.number })),
);
find("#let-out").addEventListener("click", () =>
  attempt(async () => {
    try {
      const ticket = await call("POST", "team/exits", { number: leaving.number });
      find("#exit-result").hidden = true;
      find("#exited").textContent = `Salida del boleto ${ticket.number} registrada.`;
      find("#exited").hidden = false;
      exit.reset();
      exit.elements.number.focus();
    } catch (error) {
      // Se le acabó el tiempo para salir mientras esperaba: enseña cuánto debe ahora.
      if (error.status === 409) await lookUp(leaving.number);
      throw error;
    }
  }),
);

function insideItem(ticket) {
  const item = document.createElement("li");
  const text = document.createElement("span");
  text.textContent = `${ticket.number} · entró ${ticket.entered_label} · debe ${pesos(ticket.due_cents)}`;
  item.append(text);
  if (ticket.lost_paid) {
    text.textContent += " · boleto perdido pagado";
    return item;
  }
  const lost = document.createElement("button");
  lost.type = "button";
  lost.textContent = "Perdió su boleto";
  lost.addEventListener("click", () =>
    attempt(() => proposeTeam({ kind: "ticket", number: ticket.number, lost: true })),
  );
  item.append(lost);
  return item;
}

async function loadInside() {
  const { tickets } = await call("GET", "team/tickets");
  find("#inside-count").textContent =
    tickets.length === 1 ? "1 carro dentro" : `${tickets.length} carros dentro`;
  find("#inside-list").replaceChildren(...tickets.map(insideItem));
}
find("#refresh").addEventListener("click", () => attempt(loadInside));

const pension = find("#pension");
let pensionFound = null;
pension.addEventListener("submit", (event) => {
  event.preventDefault();
  find("#pension-result").hidden = true;
  attempt(async () => {
    pensionFound = await call("GET", `team/pensions/${numberOf(pension)}`);
    find("#pension-detail").textContent =
      `Pensión ${pensionFound.number}: ${pensionStatus(pensionFound)}`;
    find("#charge-month").textContent = `Cobrar un mes: ${pesos(pensionFound.monthly_cents)}`;
    find("#pension-result").hidden = false;
  });
});
find("#charge-month").addEventListener("click", () =>
  attempt(() => proposeTeam({ kind: "pension", number: pensionFound.number })),
);

ready();
