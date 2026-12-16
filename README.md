# Estacionamiento

Cobra boletos por hora y pensiones con CoDi o en efectivo, sin fila a la salida.

Es un módulo de [SALE](https://github.com/sale-mx/sale-modulo): se enciende en SALE Negocio. El conductor escanea el QR del estacionamiento, escribe el número de su boleto, ve su tiempo y la tarifa, y paga desde su celular antes de llegar a la caseta. En la caseta, tu equipo registra entradas y salidas, y cobra ahí mismo con CoDi o en efectivo.

| Quien paga                                         | Tu caseta, en SALE Cobros                            | Tú, en SALE Negocio                                            |
| -------------------------------------------------- | ---------------------------------------------------- | -------------------------------------------------------------- |
| ![Ve su tiempo y la tarifa.](capturas/cliente.png) | ![Registra entradas y salidas.](capturas/equipo.png) | ![Tu corte, tu tarifa y tus pensiones.](capturas/comercio.png) |

## Cómo funciona

- **Entrada:** la caseta escribe el número del boleto de papel, o lo lee con un lector de códigos de barras.
- **Pago:** el conductor paga desde su celular, o la caseta le cobra con CoDi o en efectivo ("Cobrado fuera de SALE"). El total lo calcula el módulo con tu tarifa: primera hora, fracciones, tolerancia, máximo por día y boleto perdido.
- **Salida:** la caseta escribe el boleto y lo ve en verde si ya pagó. Después de pagar hay unos minutos para salir; si se queda más, paga solo la diferencia.
- **Boleto perdido:** la caseta lo busca entre los carros que entraron por ella y cobra el cargo por boleto perdido más el tiempo. Si entró por otra caseta, se cobra allá.
- **Pensiones:** das de alta cada pensión con su número y su cuota. El pensionado escanea, escribe su número y paga su mes; tú ves quién está al corriente. SALE no cobra solo cada mes: cada mes se paga escaneando.
- **Pagado dos veces:** si el conductor paga desde su celular y la caseta le cobra al mismo tiempo, el corte te dice cuánto devolver.
- **Carro que se fue sin registrar su salida:** lo cierras sin cobrar desde tu panel, y su boleto se vuelve a poder usar. La caseta no puede hacerlo.
- **Corte de hoy:** entradas, salidas, carros dentro, lo cobrado con SALE y fuera de SALE, por caseta, y lo de pensiones.

Después de pagar, SALE no deja enseñarle al conductor un pase de salida: la caseta lo confirma en su pantalla.

## Qué guarda

- La tarifa de cada estacionamiento
- Número de boleto, hora de entrada y salida, y la caseta; sin placas
- Número de pensión, cuota y fecha pagada; sin nombres
- Monto y caseta de cada cobro, sin datos de quien pagó

## Para desarrollarlo

Necesitas Docker, Go, Node y pnpm. Corre `make dev` y abre http://localhost:8780: ahí pagas con el banco simulado. Los demás comandos están en el `Makefile`.

## Para publicarlo

En Google Cloud, con `infra/produccion.env` (copia `infra/produccion.env.example`):

1. `make publicar`
2. `make registro SALE=… DIRECCION=…` y luego `make secreto`

## Licencia

[MIT](LICENSE).
