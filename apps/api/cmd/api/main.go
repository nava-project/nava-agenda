// Command api arranca el proceso HTTP del sistema de agenda. Solo carga
// configuración, construye dependencias, registra rutas y controla el
// apagado: no contiene reglas de negocio ni SQL, según
// nava-docs/agenda/04-arquitectura/backend-go.md.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"nava-agenda/internal/modules/access"
	accesshttpapi "nava-agenda/internal/modules/access/httpapi"
	accesspostgres "nava-agenda/internal/modules/access/postgres"
	appointmentnoticepostgres "nava-agenda/internal/modules/appointmentnotice/postgres"
	"nava-agenda/internal/modules/auth"
	authhttpapi "nava-agenda/internal/modules/auth/httpapi"
	authpostgres "nava-agenda/internal/modules/auth/postgres"
	"nava-agenda/internal/modules/booking"
	bookinghttpapi "nava-agenda/internal/modules/booking/httpapi"
	bookingpostgres "nava-agenda/internal/modules/booking/postgres"
	"nava-agenda/internal/modules/catalog"
	cataloghttpapi "nava-agenda/internal/modules/catalog/httpapi"
	catalogpostgres "nava-agenda/internal/modules/catalog/postgres"
	"nava-agenda/internal/modules/customeraccess"
	customeraccesshttpapi "nava-agenda/internal/modules/customeraccess/httpapi"
	customeraccesspostgres "nava-agenda/internal/modules/customeraccess/postgres"
	"nava-agenda/internal/modules/googlecalendar"
	googlecalendargoogle "nava-agenda/internal/modules/googlecalendar/google"
	googlecalendarhttpapi "nava-agenda/internal/modules/googlecalendar/httpapi"
	googlecalendarpostgres "nava-agenda/internal/modules/googlecalendar/postgres"
	"nava-agenda/internal/modules/nexosaccess"
	nexosaccesshttpapi "nava-agenda/internal/modules/nexosaccess/httpapi"
	nexosaccesspostgres "nava-agenda/internal/modules/nexosaccess/postgres"
	"nava-agenda/internal/modules/notification"
	notificationhttpapi "nava-agenda/internal/modules/notification/httpapi"
	notificationpostgres "nava-agenda/internal/modules/notification/postgres"
	"nava-agenda/internal/modules/publicbooking"
	publicbookinggoogle "nava-agenda/internal/modules/publicbooking/google"
	publicbookinghttpapi "nava-agenda/internal/modules/publicbooking/httpapi"
	publicbookingpostgres "nava-agenda/internal/modules/publicbooking/postgres"
	"nava-agenda/internal/modules/reviews"
	reviewshttpapi "nava-agenda/internal/modules/reviews/httpapi"
	reviewspostgres "nava-agenda/internal/modules/reviews/postgres"
	"nava-agenda/internal/modules/schedule"
	schedulehttpapi "nava-agenda/internal/modules/schedule/httpapi"
	schedulepostgres "nava-agenda/internal/modules/schedule/postgres"
	"nava-agenda/internal/modules/shops"
	shopsgoogle "nava-agenda/internal/modules/shops/google"
	shopshttpapi "nava-agenda/internal/modules/shops/httpapi"
	shopspostgres "nava-agenda/internal/modules/shops/postgres"
	"nava-agenda/internal/modules/signup"
	signuphttpapi "nava-agenda/internal/modules/signup/httpapi"
	signuppostgres "nava-agenda/internal/modules/signup/postgres"
	"nava-agenda/internal/modules/staff"
	staffhttpapi "nava-agenda/internal/modules/staff/httpapi"
	staffpostgres "nava-agenda/internal/modules/staff/postgres"
	"nava-agenda/internal/platform/apperr"
	"nava-agenda/internal/platform/clientip"
	"nava-agenda/internal/platform/clock"
	"nava-agenda/internal/platform/config"
	"nava-agenda/internal/platform/database"
	"nava-agenda/internal/platform/httpserver"
	"nava-agenda/internal/platform/idempotency"
	"nava-agenda/internal/platform/observability"

	"github.com/go-chi/chi/v5"
)

const shutdownGracePeriod = 10 * time.Second

func main() {
	if err := run(); err != nil {
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	logger := observability.NewLogger(cfg.LogLevel)

	// La aplicación se conecta como agenda_app (cfg.DatabaseURL), nunca
	// como agenda_migrator ni superusuario. Un fallo aquí impide arrancar:
	// el mensaje no incluye el error crudo del driver para no arriesgar un
	// fragmento del DSN en el log de arranque (mismo criterio que
	// DB.HealthCheck).
	db, err := database.NewDB(cfg.DatabaseURL, cfg)
	if err != nil {
		logger.Error("no se pudo iniciar el pool de base de datos")
		return errors.New("database: fallo al iniciar el pool")
	}
	defer db.Close()

	router, err := buildRouter(db, logger, cfg)
	if err != nil {
		logger.Error(err.Error())
		return errors.New("http: fallo al ensamblar el router")
	}

	server := httpserver.New(cfg.HTTPAddr, router)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	serveErr := make(chan error, 1)
	go func() {
		logger.Info("servidor http iniciado", "addr", cfg.HTTPAddr, "environment", cfg.Environment)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
			return
		}
		serveErr <- nil
	}()

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownGracePeriod)
	defer cancel()

	logger.Info("apagando servidor http")
	if err := server.Shutdown(shutdownCtx); err != nil {
		logger.Error("apagado forzado del servidor http", "error", err)
		return err
	}

	return nil
}

// buildRouter ensambla el *chi.Mux completo de la aplicación: middleware
// base, las tres audiencias y las rutas de cada módulo ya implementado.
// Extraído de run() (sin escuchar ni apagar el servidor HTTP) para que la
// prueba estructural de HU-006 (TestPrivateRouteInventory_* en
// router_inventory_test.go) pueda construir el router REAL de producción,
// caminarlo con chi.Walk y confirmar que toda ruta bajo /api/v1/private
// exige sesión válida (CA-006-04), sin volver a levantar el servidor.
func buildRouter(db *database.DB, logger *slog.Logger, cfg config.Config) (*chi.Mux, error) {
	// httpserver.NewRouter monta las tres audiencias de
	// nava-docs/agenda/04-arquitectura/backend-go.md (/api/v1/public, /api/v1/customer,
	// /api/v1/private) sobre Chi v5 (DEC-034) con el middleware base ya
	// aplicado, y devuelve el subrouter real de /api/v1/private: es el
	// ÚNICO lugar donde se monta middleware y rutas privadas (paso 8,
	// autenticación) para que CA-006-04 se cumpla sin excepciones.
	router, private := httpserver.NewRouter(logger)
	router.Get("/health", httpserver.HealthHandler())
	router.Get("/health/db", httpserver.DatabaseHealthHandler(db))

	trustedProxies, err := clientip.ParseTrustedProxies(cfg.TrustedProxies)
	if err != nil {
		return nil, errors.New("clientip: fallo al parsear APP_TRUSTED_PROXIES")
	}
	hmacSecret := []byte(cfg.AuthHMACSecret)

	// HU-007: defensa escalonada contra abuso del login. throttleService
	// registra el intento y decide el escalamiento ANTES de que
	// LoginService resuelva tenant o evalúe contraseña (DEC-061, CA-007-02).
	throttleService := auth.NewThrottleService(
		authpostgres.NewThrottleRepository(db),
		auth.ThrottleConfig{
			WindowSeconds:     cfg.LoginThrottleWindowSeconds,
			EscalationSeconds: cfg.LoginThrottleEscalationSeconds,
			Threshold:         cfg.LoginThrottleThreshold,
			RetentionSeconds:  cfg.LoginThrottleRetentionSeconds,
		},
		hmacSecret,
		clock.System{},
	)

	// HU-005: inicio de sesión, público (DEC-055, sin middleware de
	// autenticación: sería circular, CT-003 resuelta). El servicio no
	// importa Chi ni PostgreSQL; solo el repositorio (authpostgres) y el
	// handler (authhttpapi) lo hacen.
	loginService, err := auth.NewLoginService(
		authpostgres.New(db),
		auth.NewArgon2Hasher(),
		auth.NewCryptoTokenGenerator(),
		clock.System{},
		throttleService,
	)
	if err != nil {
		return nil, errors.New("auth: fallo al iniciar LoginService")
	}
	loginHandler := authhttpapi.NewLoginHandler(loginService, authhttpapi.DefaultCookieConfig(), trustedProxies)
	router.Post("/api/v1/public/auth/login", loginHandler.ServeHTTP)

	// HU-007: reto telefónico que desbloquea el login tras el escalamiento.
	// Usa el proveedor WhatsApp seleccionado y el marcador local seguro solo
	// para local/test sin configuración Meta.
	whatsAppOTPProvider := selectWhatsAppOTPProvider(cfg, logger, hmacSecret)
	challengeEmailSender := selectChallengeEmailSender(cfg, logger)
	if capturePath := os.Getenv("APP_PHONE_CHALLENGE_CAPTURE_FILE"); capturePath != "" {
		// Doble candado de entorno (aquí y en el propio nombre de la
		// variable): la captura de código en claro en un archivo NUNCA
		// puede activarse fuera de local/test, sin importar qué valor
		// llegue por variable de entorno en un despliegue real.
		if cfg.Environment != "local" && cfg.Environment != "test" {
			return nil, errors.New(
				"auth: APP_PHONE_CHALLENGE_CAPTURE_FILE solo puede usarse en local/test (uso exclusivo de e2e)")
		}
		whatsAppOTPProvider = auth.NewCapturingWhatsAppOTPProvider(whatsAppOTPProvider, capturePath)
		challengeEmailSender = auth.NewCapturingChallengeEmailSender(challengeEmailSender, capturePath)
	}
	phoneChallengeService := auth.NewPhoneChallengeServiceWithOTPProvider(
		authpostgres.NewPhoneChallengeRepository(db),
		whatsAppOTPProvider,
		auth.PhoneChallengeConfig{
			ExpiresSeconds:        cfg.PhoneChallengeExpiresSeconds,
			RateWindowSeconds:     cfg.PhoneChallengeRateWindowSeconds,
			RateMaxActive:         cfg.PhoneChallengeRateMaxActive,
			ResendCooldownSeconds: cfg.PhoneChallengeResendCooldownSeconds,
		},
	).WithEmailSender(challengeEmailSender)
	challengeHandler := authhttpapi.NewChallengeHandler(phoneChallengeService, throttleService, trustedProxies)
	challengeVerifyHandler := authhttpapi.NewChallengeVerifyHandler(phoneChallengeService, throttleService, trustedProxies)
	// Issue #889 (DEC-199): registro por invitación. Público: el enlace de un solo uso es la
	// credencial. Su contador por IP usa otro secreto, así que sus huellas no se mezclan con las
	// del login en la misma tabla.
	signupSender, signupWhatsApp, err := selectSignupCodeSender(cfg, logger)
	if err != nil {
		return nil, err
	}
	signupThrottle := func(prefix string, threshold int) signupLimiter {
		return signupLimiter{auth.NewThrottleService(
			authpostgres.NewThrottleRepository(db),
			auth.ThrottleConfig{WindowSeconds: 900, EscalationSeconds: 900, Threshold: threshold, RetentionSeconds: 3600},
			append([]byte(prefix), hmacSecret...),
			clock.System{},
		)}
	}
	// Un solo geocodificador para Configuración y para el registro del independiente (DEC-202).
	geocoder := buildGeocoder(logger, cfg)
	signupService := signup.NewService(signup.Deps{
		Repo:   signuppostgres.New(db),
		Hasher: auth.NewArgon2Hasher(),
		ValidatePassword: func(password, email string) error {
			return auth.ValidateNewPassword(password, email, "", auth.NewArgon2Hasher())
		},
		ValidateLogo: func(declaredType string, data []byte) (string, error) {
			logo, err := shops.ValidateLogo(declaredType, data)
			return logo.ContentType, err
		},
		Limiter: signupThrottle("signup|", 10),
		// Pedir códigos tiene su propio contador: cada envío cuesta un correo o un mensaje de WhatsApp.
		CodeLimiter:       signupThrottle("signup-code|", 10),
		Sender:            signupSender,
		Secret:            append([]byte("signup-code-secret|"), hmacSecret...),
		WhatsAppAvailable: signupWhatsApp,
		Geocoder:          newSignupGeocoder(geocoder),
	})
	signupHandler := signuphttpapi.NewHandler(signupService, trustedProxies)
	router.Get("/api/v1/public/signup/{token}", signupHandler.Status)
	router.Post("/api/v1/public/signup/{token}/code", signupHandler.SendCode)
	router.Post("/api/v1/public/signup/{token}", signupHandler.Register)

	router.Post("/api/v1/public/auth/challenge", challengeHandler.ServeHTTP)
	router.Post("/api/v1/public/auth/challenge/verify", challengeVerifyHandler.ServeHTTP)

	// HU-090: entrada pública de reservas. Resuelve el slug de la ruta a
	// un negocio habilitado sin sesión y sin que el cliente pueda fijar
	// businessId (CA-090-03); registrada sobre el router público
	// completo, igual que login/challenge, nunca sobre `private`.
	// El horario de hoy del perfil público (DEC-182) aplica el calendario de
	// festivos colombianos de schedule; publicbooking no importa schedule.
	publicBookingService := publicbooking.NewService(publicbookingpostgres.New(db)).
		WithOpeningCalendar(nil, func(date time.Time) (string, bool) {
			holiday, ok := schedule.IsColombianHoliday(date)
			return holiday.Name, ok
		})
	resolveBusinessHandler := publicbookinghttpapi.NewResolveBusinessHandler(publicBookingService)
	router.Get("/api/v1/public/businesses/{slug}", resolveBusinessHandler.ServeHTTP)
	listPublicServicesHandler := publicbookinghttpapi.NewListPublicServicesHandler(publicBookingService)
	router.Get("/api/v1/public/businesses/{slug}/services", listPublicServicesHandler.ServeHTTP)

	// HU-101 (DEC-129): calificación y reseñas de Google del negocio. Mismo
	// criterio sin sesión; la caché de 6 horas y la clave de servidor viven en el
	// adaptador, y sin ficha, sin credencial o ante un fallo responde vacío.
	googleReviewsHandler := publicbookinghttpapi.NewGetPublicGoogleReviewsHandler(
		publicbooking.NewGoogleReviewsService(publicBookingService, buildGoogleReviewsProvider(logger, cfg), logger))
	router.Get("/api/v1/public/businesses/{slug}/reviews", googleReviewsHandler.ServeHTTP)

	// HU-092: selección pública de profesional. Mismo criterio de resolución
	// sin sesión que HU-090/HU-091; serviceId nunca se confía sin
	// revalidar pertenencia y vigencia contra el negocio resuelto por slug.
	listPublicProfessionalsHandler := publicbookinghttpapi.NewListPublicProfessionalsHandler(publicBookingService)
	router.Get("/api/v1/public/businesses/{slug}/services/{serviceId}/professionals", listPublicProfessionalsHandler.ServeHTTP)

	// DEC-162: agregado profesionales-servicios para clientes de solo lectura (el
	// agente Odin): todos los profesionales elegibles con los ids de sus servicios
	// activos en UNA lectura, en vez de GET .../services/{serviceId}/professionals
	// por servicio. Mismo criterio sin sesión; el tenant sale solo del slug.
	listPublicProfessionalsWithServicesHandler := publicbookinghttpapi.NewListPublicProfessionalsWithServicesHandler(publicBookingService)
	router.Get("/api/v1/public/businesses/{slug}/professionals", listPublicProfessionalsWithServicesHandler.ServeHTTP)

	// DEC-127: fotografía del profesional visible en la reserva pública. Mismo
	// criterio sin sesión; solo sirve la imagen de quien la lista ya muestra.
	getPublicProfessionalPhotoHandler := publicbookinghttpapi.NewGetPublicProfessionalPhotoHandler(publicBookingService)
	router.Get("/api/v1/public/businesses/{slug}/professionals/{professionalId}/photo", getPublicProfessionalPhotoHandler.ServeHTTP)
	// DEC-195: logo público del negocio.
	getPublicBusinessLogoHandler := publicbookinghttpapi.NewGetPublicBusinessLogoHandler(publicBookingService)
	router.Get("/api/v1/public/businesses/{slug}/logo", getPublicBusinessLogoHandler.ServeHTTP)

	// HU-006: middleware de sesión (paso 8) montado UNA sola vez sobre el
	// subrouter privado, ANTES de registrar ninguna ruta sobre él (chi
	// exige que Use() preceda a cualquier Get/Post en ese mismo Router).
	// Toda ruta privada futura (agenda, servicios, horario, ajustes) se
	// registra sobre `private`, nunca con el patrón completo sobre
	// `router`: así hereda el middleware sin que nadie tenga que acordarse
	// de repetirlo (CA-006-04).
	sessionService := auth.NewSessionService(authpostgres.New(db), clock.System{})
	sessionMiddleware := authhttpapi.NewSessionMiddleware(sessionService, authhttpapi.DefaultCookieConfig())
	logoutHandler := authhttpapi.NewLogoutHandler(sessionService, authhttpapi.DefaultCookieConfig())
	// HU-012 (DEC-060): lectura no destructiva de contexto de sesión, para
	// que el frontend rehidrate negocio activo/expiración al abrir o
	// recargar la aplicación. Se registra sobre el mismo subrouter privado,
	// después del middleware de sesión, igual que logout (CA-006-04).
	sessionContextHandler := authhttpapi.NewSessionContextHandler(sessionService)

	private.Use(sessionMiddleware.RequireSession)
	// DEC-173: alcance por rol justo después de la sesión. El empleado solo
	// toca lo de su propio profesional; la tabla vive en access_policy.go.
	accessPolicy, err := access.NewPolicy(privateAccessPolicy)
	if err != nil {
		return nil, err
	}
	accessMiddleware := accesshttpapi.NewMiddleware(
		access.NewService(accesspostgres.New(db)), accessPolicy, privatePrefix)
	private.Use(accessMiddleware.Enforce)
	private.Post("/auth/logout", logoutHandler.ServeHTTP)
	private.Get("/auth/session", sessionContextHandler.ServeHTTP)

	// HU-020: configuración básica del negocio activo (nombre, zona
	// IANA, contacto opcional). Registrado sobre el mismo subrouter
	// privado, después del middleware de sesión, igual que las rutas de
	// auth (CA-006-04).
	shopService := shops.NewService(shopspostgres.New(db))
	getBusinessSettingsHandler := shopshttpapi.NewGetBusinessSettingsHandler(shopService)
	updateBusinessSettingsHandler := shopshttpapi.NewUpdateBusinessSettingsHandler(shopService)
	private.Get("/settings/business", getBusinessSettingsHandler.ServeHTTP)
	private.Patch("/settings/business", updateBusinessSettingsHandler.ServeHTTP)

	// HU-093: política pública de reserva y cancelación (anticipación,
	// ventana, rejilla, plazo y política de cancelación tardía). Servicio
	// propio con su propia precondición de versión (If-Match); nunca
	// comparte shopService (HU-020 no tiene versionado).
	bookingPolicyService := shops.NewBookingPolicyService(shopspostgres.NewBookingPolicyRepository(db))
	getBookingPolicyHandler := shopshttpapi.NewGetBookingPolicyHandler(bookingPolicyService)
	updateBookingPolicyHandler := shopshttpapi.NewUpdateBookingPolicyHandler(bookingPolicyService)
	private.Get("/settings/booking-policy", getBookingPolicyHandler.ServeHTTP)
	private.Put("/settings/booking-policy", updateBookingPolicyHandler.ServeHTTP)
	// DEC-169: ventana de reserva propia y opcional por profesional; sin ella, el
	// profesional hereda la del negocio.
	professionalBookingPolicyService := shops.NewProfessionalBookingPolicyService(
		shopspostgres.NewProfessionalBookingPolicyRepository(db), bookingPolicyService)
	professionalBookingPolicyHandler := shopshttpapi.NewProfessionalBookingPolicyHandler(professionalBookingPolicyService)
	private.Get("/settings/booking-policy/professionals", professionalBookingPolicyHandler.List)
	private.Put("/settings/booking-policy/professionals/{professionalId}", professionalBookingPolicyHandler.Put)
	private.Delete("/settings/booking-policy/professionals/{professionalId}", professionalBookingPolicyHandler.Delete)

	// Issue #292 (DEC-110): marca y vocabulario del negocio (color de
	// acento de una lista cerrada, palabra del negocio y del profesional).
	// Servicio propio: el contrato de HU-020 declara exactamente cuatro
	// campos (CA-020-07) y no se amplía; sin versionado, la última
	// escritura gana porque son preferencias de presentación.
	brandService := shops.NewBrandService(shopspostgres.NewBrandRepository(db), geocoder)
	panelProfileService := shops.NewPanelProfileService(shopspostgres.NewPanelProfileRepository(db))
	getBrandHandler := shopshttpapi.NewGetBrandHandler(brandService, panelProfileService)
	updateBrandHandler := shopshttpapi.NewUpdateBrandHandler(brandService, panelProfileService)
	private.Get("/settings/brand", getBrandHandler.ServeHTTP)
	private.Patch("/settings/brand", updateBrandHandler.ServeHTTP)
	// DEC-195: logo del negocio (PUT binario, GET con ETag, DELETE idempotente).
	logoHandler := shopshttpapi.NewLogoHandler(shops.NewLogoService(shopspostgres.NewLogoRepository(db)))
	private.Put("/settings/brand/logo", logoHandler.Put)
	private.Get("/settings/brand/logo", logoHandler.Get)
	private.Delete("/settings/brand/logo", logoHandler.Delete)

	// DEC-139: canal del código del reto adicional de acceso (correo, WhatsApp o
	// ambos) del negocio de la sesión. Sin versionado: la última escritura gana.
	loginOTPService := shops.NewLoginOTPService(shopspostgres.NewLoginOTPRepository(db))
	getLoginOTPHandler := shopshttpapi.NewGetLoginOTPHandler(loginOTPService)
	updateLoginOTPHandler := shopshttpapi.NewUpdateLoginOTPHandler(loginOTPService)
	private.Get("/settings/login-otp", getLoginOTPHandler.ServeHTTP)
	private.Patch("/settings/login-otp", updateLoginOTPHandler.ServeHTTP)
	reminderSettingsService := shops.NewReminderSettingsService(
		shopspostgres.NewReminderSettingsRepository(db, appointmentnoticepostgres.NewEnqueuer()))
	private.Get("/settings/reminders", shopshttpapi.NewGetReminderSettingsHandler(reminderSettingsService).ServeHTTP)
	private.Patch("/settings/reminders", shopshttpapi.NewUpdateReminderSettingsHandler(reminderSettingsService).ServeHTTP)

	// Issue #887 (DEC-198): avisos y recordatorios por correo a quien atiende. Guardar las
	// preferencias regenera, en la misma transacción, los avisos previos de sus turnos futuros.
	// DEC-200: WhatsApp como segundo canal de los avisos al profesional, tras una bandera apagada
	// por omisión; sin ella la pantalla no lo ofrece y el guardado lo rechaza.
	professionalNoticeHandler := shopshttpapi.NewProfessionalNoticeHandler(shops.NewProfessionalNoticeService(
		shopspostgres.NewProfessionalNoticeRepository(db, appointmentnoticepostgres.NewEnqueuer())).
		WithWhatsApp(cfg.ProfessionalNoticeWhatsAppEnabled))
	private.Get("/settings/professional-notices", professionalNoticeHandler.List)
	private.Put("/settings/professional-notices/{professionalId}", professionalNoticeHandler.Put)
	private.Get("/settings/professional-notice-templates", professionalNoticeHandler.ListTemplates)
	private.Put("/settings/professional-notice-templates/{kind}", professionalNoticeHandler.PutTemplate)
	private.Delete("/settings/professional-notice-templates/{kind}", professionalNoticeHandler.ResetTemplate)

	// Issue #304 (DEC-117): enlace público de reservas del negocio de la
	// sesión, generado `<nombre><código>` en la primera lectura si aún no
	// existe. Solo lectura: no hay editar ni regenerar.
	publicLinkService := shops.NewPublicLinkService(shopspostgres.NewPublicLinkRepository(db))
	getPublicLinkHandler := shopshttpapi.NewGetPublicLinkHandler(publicLinkService)
	private.Get("/settings/public-link", getPublicLinkHandler.ServeHTTP)

	// HU-021: registro y listado de profesionales del negocio activo.
	// staffpostgres.New recibe el mismo idempotency.SQLCoordinator real que
	// protege el alta (RN-IDE-01, DEC-043), coordinado dentro de la misma
	// InTenantTx que el INSERT (staff/postgres/repository.go).
	staffService := staff.NewService(staffpostgres.New(db, idempotency.NewSQLCoordinator()))
	listProfessionalsHandler := staffhttpapi.NewListProfessionalsHandler(staffService)
	getProfessionalHandler := staffhttpapi.NewGetProfessionalHandler(staffService)
	createProfessionalHandler := staffhttpapi.NewCreateProfessionalHandler(staffService)
	renameProfessionalHandler := staffhttpapi.NewUpdateProfessionalHandler(staffService)
	putProfessionalPhotoHandler := staffhttpapi.NewPutProfessionalPhotoHandler(staffService)
	getProfessionalPhotoHandler := staffhttpapi.NewGetProfessionalPhotoHandler(staffService)
	deleteProfessionalPhotoHandler := staffhttpapi.NewDeleteProfessionalPhotoHandler(staffService)
	// DEC-100: el usuario autenticado declara cuál profesional es (opcional). Actúa
	// siempre sobre el principal de la sesión, nunca sobre otro usuario.
	getMyProfessionalHandler := staffhttpapi.NewGetMyProfessionalHandler(staffService)
	linkMyProfessionalHandler := staffhttpapi.NewLinkMyProfessionalHandler(staffService)
	unlinkMyProfessionalHandler := staffhttpapi.NewUnlinkMyProfessionalHandler(staffService)
	googleCalendarService, err := buildGoogleCalendarService(db, logger, cfg)
	if err != nil {
		return nil, err
	}
	// DEC-100: cambiar o quitar el vínculo desconecta el Google Calendar del
	// profesional anterior, para que quien lo tome después no herede una cuenta ajena.
	staffService.ObserveLinkReleased(googleCalendarService)
	googleCalendarHandlers := googlecalendarhttpapi.New(googleCalendarService)
	private.Get("/integrations/google-calendar", googleCalendarHandlers.Get)
	private.Patch("/integrations/google-calendar", googleCalendarHandlers.UpdateReminder)
	private.Delete("/integrations/google-calendar", googleCalendarHandlers.Disconnect)
	private.Post("/integrations/google-calendar/connect", googleCalendarHandlers.Connect)
	private.Post("/integrations/google-calendar/sync", googleCalendarHandlers.SyncNow)
	private.Post("/integrations/google-calendar/callback", googleCalendarHandlers.Callback)

	private.Get("/me/professional", getMyProfessionalHandler.ServeHTTP)
	private.Put("/me/professional", linkMyProfessionalHandler.ServeHTTP)
	private.Delete("/me/professional", unlinkMyProfessionalHandler.ServeHTTP)
	private.Get("/professionals", listProfessionalsHandler.ServeHTTP)
	private.Post("/professionals", createProfessionalHandler.ServeHTTP)
	private.Get("/professionals/{professionalId}", getProfessionalHandler.ServeHTTP)
	private.Patch("/professionals/{professionalId}", renameProfessionalHandler.ServeHTTP)
	private.Put("/professionals/{professionalId}/photo", putProfessionalPhotoHandler.ServeHTTP)
	private.Get("/professionals/{professionalId}/photo", getProfessionalPhotoHandler.ServeHTTP)
	private.Delete("/professionals/{professionalId}/photo", deleteProfessionalPhotoHandler.ServeHTTP)

	// HU-022: catálogo básico de servicios del negocio activo.
	// catalogpostgres.New recibe el mismo idempotency.SQLCoordinator real
	// que protege el alta (RN-IDE-01, DEC-043), coordinado dentro de la
	// misma InTenantTx que el INSERT (catalog/postgres/repository.go).
	catalogService := catalog.NewService(catalogpostgres.New(db, idempotency.NewSQLCoordinator()))
	listServicesHandler := cataloghttpapi.NewListServicesHandler(catalogService)
	getServiceHandler := cataloghttpapi.NewGetServiceHandler(catalogService)
	createServiceHandler := cataloghttpapi.NewCreateServiceHandler(catalogService)
	updateServiceHandler := cataloghttpapi.NewUpdateServiceHandler(catalogService)
	private.Get("/services", listServicesHandler.ServeHTTP)
	private.Post("/services", createServiceHandler.ServeHTTP)
	private.Get("/services/{serviceId}", getServiceHandler.ServeHTTP)
	private.Patch("/services/{serviceId}", updateServiceHandler.ServeHTTP)

	// HU-024: ciclo de vida del catálogo (desactivar/reactivar), mismo
	// catalogService que HU-022: un único núcleo dueño de `service`.
	getDeactivationImpactHandler := cataloghttpapi.NewGetServiceDeactivationImpactHandler(catalogService)
	deactivateServiceHandler := cataloghttpapi.NewDeactivateServiceHandler(catalogService)
	reactivateServiceHandler := cataloghttpapi.NewReactivateServiceHandler(catalogService)
	private.Get("/services/{serviceId}/deactivation-impact", getDeactivationImpactHandler.ServeHTTP)
	private.Post("/services/{serviceId}/deactivate", deactivateServiceHandler.ServeHTTP)
	private.Post("/services/{serviceId}/reactivate", reactivateServiceHandler.ServeHTTP)

	// HU-023: asignación de servicios a profesionales. AssignmentService (catalog,
	// dueño de la intención "qué servicios se prestan") colabora con staff
	// SOLO a través de staff.ProfessionalLookup(staffService), un puerto pequeño
	// que satisface catalog.ProfessionalPort de forma puramente estructural: ni
	// catalog importa staff, ni staff importa catalog. cmd/api es la única
	// raíz de composición que conoce ambos módulos a la vez.
	assignmentService := catalog.NewAssignmentService(
		catalogpostgres.NewAssignmentRepository(db),
		staff.NewProfessionalLookup(staffService),
	)
	listAssignmentsHandler := cataloghttpapi.NewListAssignmentsHandler(assignmentService)
	assignServiceHandler := cataloghttpapi.NewAssignServiceHandler(assignmentService)
	unassignServiceHandler := cataloghttpapi.NewUnassignServiceHandler(assignmentService)
	private.Get("/professionals/{professionalId}/services", listAssignmentsHandler.ServeHTTP)
	private.Put("/professionals/{professionalId}/services/{serviceId}", assignServiceHandler.ServeHTTP)
	private.Delete("/professionals/{professionalId}/services/{serviceId}", unassignServiceHandler.ServeHTTP)

	// HU-040: horario laboral recurrente de cada profesional. scheduleService
	// (schedule, dueño de la intención "cuándo trabaja cada profesional")
	// colabora con staff SOLO a través de staff.ProfessionalLookup(staffService),
	// mismo puerto y mismo criterio que catalog.AssignmentService frente a
	// HU-023: ni schedule importa staff, ni staff importa schedule.
	scheduleService := schedule.NewService(
		schedulepostgres.New(db, idempotency.NewSQLCoordinator()).WithSyncHook(googlecalendarpostgres.NewEnqueuer()),
		staff.NewProfessionalLookup(staffService),
	)
	listWorkingHoursHandler := schedulehttpapi.NewListWorkingHoursHandler(scheduleService)
	getWorkingHourHandler := schedulehttpapi.NewGetWorkingHourHandler(scheduleService)
	createWorkingHourHandler := schedulehttpapi.NewCreateWorkingHourHandler(scheduleService)
	updateWorkingHourHandler := schedulehttpapi.NewUpdateWorkingHourHandler(scheduleService)
	deleteWorkingHourHandler := schedulehttpapi.NewDeleteWorkingHourHandler(scheduleService)
	private.Get("/professionals/{professionalId}/working-hours", listWorkingHoursHandler.ServeHTTP)
	private.Post("/professionals/{professionalId}/working-hours", createWorkingHourHandler.ServeHTTP)
	private.Get("/professionals/{professionalId}/working-hours/{workingHourId}", getWorkingHourHandler.ServeHTTP)
	private.Patch("/professionals/{professionalId}/working-hours/{workingHourId}", updateWorkingHourHandler.ServeHTTP)
	private.Delete("/professionals/{professionalId}/working-hours/{workingHourId}", deleteWorkingHourHandler.ServeHTTP)

	// HU-041: excepciones de jornada y festivos. Mismo scheduleService de
	// HU-040 (mismo módulo, misma tabla de tenant/profesional): solo se agregan
	// handlers y rutas nuevas.
	getHolidayCalendarHandler := schedulehttpapi.NewGetHolidayCalendarHandler(scheduleService)
	updateHolidayCalendarHandler := schedulehttpapi.NewUpdateHolidayCalendarHandler(scheduleService)
	listScheduleExceptionsHandler := schedulehttpapi.NewListScheduleExceptionsHandler(scheduleService)
	getScheduleExceptionHandler := schedulehttpapi.NewGetScheduleExceptionHandler(scheduleService)
	createScheduleExceptionHandler := schedulehttpapi.NewCreateScheduleExceptionHandler(scheduleService)
	updateScheduleExceptionHandler := schedulehttpapi.NewUpdateScheduleExceptionHandler(scheduleService)
	deleteScheduleExceptionHandler := schedulehttpapi.NewDeleteScheduleExceptionHandler(scheduleService)
	listColombianHolidaysHandler := schedulehttpapi.NewListColombianHolidaysHandler()
	private.Get("/professionals/{professionalId}/holiday-calendar", getHolidayCalendarHandler.ServeHTTP)
	private.Patch("/professionals/{professionalId}/holiday-calendar", updateHolidayCalendarHandler.ServeHTTP)
	private.Get("/professionals/{professionalId}/schedule-exceptions", listScheduleExceptionsHandler.ServeHTTP)
	private.Post("/professionals/{professionalId}/schedule-exceptions", createScheduleExceptionHandler.ServeHTTP)
	private.Get("/professionals/{professionalId}/schedule-exceptions/{exceptionId}", getScheduleExceptionHandler.ServeHTTP)
	private.Patch("/professionals/{professionalId}/schedule-exceptions/{exceptionId}", updateScheduleExceptionHandler.ServeHTTP)
	private.Delete("/professionals/{professionalId}/schedule-exceptions/{exceptionId}", deleteScheduleExceptionHandler.ServeHTTP)
	private.Get("/schedule/colombian-holidays", listColombianHolidaysHandler.ServeHTTP)

	// HU-042: bloqueos de agenda. Mismo scheduleService de HU-040/HU-041
	// (mismo módulo, misma tabla de tenant/profesional): solo se agregan
	// handlers y rutas nuevas.
	listTimeBlocksHandler := schedulehttpapi.NewListTimeBlocksHandler(scheduleService)
	getTimeBlockHandler := schedulehttpapi.NewGetTimeBlockHandler(scheduleService)
	createTimeBlockHandler := schedulehttpapi.NewCreateTimeBlockHandler(scheduleService)
	deleteTimeBlockHandler := schedulehttpapi.NewDeleteTimeBlockHandler(scheduleService)
	effectiveBlocksHandler := schedulehttpapi.NewEffectiveBlocksHandler(scheduleService)
	listTimeBlockSeriesHandler := schedulehttpapi.NewListTimeBlockSeriesHandler(scheduleService)
	getTimeBlockSeriesHandler := schedulehttpapi.NewGetTimeBlockSeriesHandler(scheduleService)
	createTimeBlockSeriesHandler := schedulehttpapi.NewCreateTimeBlockSeriesHandler(scheduleService)
	updateTimeBlockSeriesHandler := schedulehttpapi.NewUpdateTimeBlockSeriesHandler(scheduleService)
	deleteTimeBlockSeriesHandler := schedulehttpapi.NewDeleteTimeBlockSeriesHandler(scheduleService)
	addSeriesDateHandler := schedulehttpapi.NewAddSeriesDateHandler(scheduleService)
	removeSeriesDateHandler := schedulehttpapi.NewRemoveSeriesDateHandler(scheduleService)
	addSeriesExceptionHandler := schedulehttpapi.NewAddSeriesExceptionHandler(scheduleService)
	removeSeriesExceptionHandler := schedulehttpapi.NewRemoveSeriesExceptionHandler(scheduleService)
	// /time-blocks/effective se registra ANTES de /time-blocks/{blockId}:
	// chi resuelve el segmento literal "effective" con prioridad sobre el
	// parámetro {blockId} sin importar el orden de registro, pero declararla
	// primero documenta la intención para quien lea este archivo.
	private.Get("/professionals/{professionalId}/time-blocks/effective", effectiveBlocksHandler.ServeHTTP)
	private.Get("/professionals/{professionalId}/time-blocks", listTimeBlocksHandler.ServeHTTP)
	private.Post("/professionals/{professionalId}/time-blocks", createTimeBlockHandler.ServeHTTP)
	private.Get("/professionals/{professionalId}/time-blocks/{blockId}", getTimeBlockHandler.ServeHTTP)
	private.Delete("/professionals/{professionalId}/time-blocks/{blockId}", deleteTimeBlockHandler.ServeHTTP)
	private.Get("/professionals/{professionalId}/time-block-series", listTimeBlockSeriesHandler.ServeHTTP)
	private.Post("/professionals/{professionalId}/time-block-series", createTimeBlockSeriesHandler.ServeHTTP)
	private.Get("/professionals/{professionalId}/time-block-series/{seriesId}", getTimeBlockSeriesHandler.ServeHTTP)
	private.Patch("/professionals/{professionalId}/time-block-series/{seriesId}", updateTimeBlockSeriesHandler.ServeHTTP)
	private.Delete("/professionals/{professionalId}/time-block-series/{seriesId}", deleteTimeBlockSeriesHandler.ServeHTTP)
	private.Post("/professionals/{professionalId}/time-block-series/{seriesId}/dates", addSeriesDateHandler.ServeHTTP)
	private.Delete("/professionals/{professionalId}/time-block-series/{seriesId}/dates/{blockDate}", removeSeriesDateHandler.ServeHTTP)
	private.Post("/professionals/{professionalId}/time-block-series/{seriesId}/exceptions", addSeriesExceptionHandler.ServeHTTP)
	private.Delete("/professionals/{professionalId}/time-block-series/{seriesId}/exceptions/{excludedDate}", removeSeriesExceptionHandler.ServeHTTP)

	// HU-094: disponibilidad pública real. AvailabilityService (publicbooking,
	// dueño del flujo público) colabora con schedule/shops/catalog SOLO a
	// través de los puertos pequeños que publicbooking declara
	// (EffectiveDayPort/BusyBlocksPort/BookingPolicyPort/ServiceAssignmentPort/
	// AvailabilityTimezonePort), satisfechos aquí por adaptadores que viven en
	// cada módulo dueño de sus propios datos (schedule.NewAvailabilityLookup,
	// shops.NewAvailabilityBookingPolicy, shops.NewTimezoneLookup,
	// catalog.NewManualBookingCatalog ya construido para HU-061): publicbooking
	// no importa ninguno de esos tres módulos, mismo criterio que
	// ManualBookingService frente a HU-061. Se registra aquí (y no junto a
	// HU-090/091/092 más arriba) porque scheduleService/assignmentService/
	// bookingPolicyService todavía no existían en ese punto del archivo.
	// AvailabilityLookup satisface a la vez EffectiveDayPort y
	// BusyBlocksPort (ambos métodos viven en el mismo adaptador, HU-040/
	// HU-042), por eso se pasa dos veces con el mismo valor.
	scheduleAvailability := schedule.NewAvailabilityLookup(scheduleService)
	publicBookingRepo := publicbookingpostgres.New(db)
	publicAvailabilityService := publicbooking.NewAvailabilityService(
		publicBookingRepo,
		scheduleAvailability,
		scheduleAvailability,
		shops.NewAvailabilityBookingPolicy(professionalBookingPolicyService),
		catalog.NewManualBookingCatalog(catalogService, assignmentService),
		shops.NewTimezoneLookup(shopService),
		clock.System{},
	)
	listPublicAvailabilityHandler := publicbookinghttpapi.NewListPublicAvailabilityHandler(publicAvailabilityService)
	router.Get("/api/v1/public/businesses/{slug}/services/{serviceId}/professionals/{professionalId}/availability", listPublicAvailabilityHandler.ServeHTTP)

	// DEC-162: agregado de disponibilidad por servicio (todos los profesionales
	// elegibles en una respuesta). Reutiliza el MISMO AvailabilityService de
	// HU-094, así que ventana, rejilla, bloqueos y citas no pueden divergir de
	// la ruta por profesional, que sigue intacta.
	listPublicServiceAvailabilityHandler := publicbookinghttpapi.NewListPublicServiceAvailabilityHandler(publicAvailabilityService)
	router.Get("/api/v1/public/businesses/{slug}/services/{serviceId}/availability", listPublicServiceAvailabilityHandler.ServeHTTP)

	// HU-061: creación manual de turnos. ManualBookingService (booking, dueño
	// de la primitiva de HU-060) colabora con catalog/schedule/shops SOLO a
	// través de los puertos pequeños que booking declara
	// (ProfessionalServicePort/BlockCheckPort/TimezonePort), satisfechos aquí por
	// adaptadores que viven en cada módulo dueño de sus propios datos
	// (catalog.NewManualBookingCatalog, schedule.NewManualBookingBlocks,
	// shops.NewTimezoneLookup): booking nunca importa esos tres módulos, ni
	// viceversa (mismo criterio que catalog/schedule frente a staff, HU-023).
	// DEC-102: cada escritura sobre `appointment` encola, en la misma transacción,
	// la publicación en Google Calendar del profesional (si tiene una conexión viva).
	// El aviso al cliente por cancelación o reprogramación del profesional se encola en
	// la misma transacción del cambio (HU-130, DEC-142); lo envía el worker.
	bookingRepo := bookingpostgres.New(db, idempotency.NewSQLCoordinator()).
		WithSyncHook(googlecalendarpostgres.NewEnqueuer()).
		WithNoticeHook(appointmentnoticepostgres.NewEnqueuer())

	// HU-097: confirmación pública concurrente. ConfirmationService
	// (publicbooking, dueño del flujo público) colabora con booking SOLO a
	// través de PublicAppointmentPort (booking.NewPublicAppointmentAdapter,
	// que reutiliza bookingRepo.CreatePublic sin duplicar SQL) y con
	// notification SOLO a través de ConfirmationEmailPort
	// (selectConfirmationEmailSender, mismo criterio que
	// selectRecoverySender frente a HU-008): publicbooking nunca importa
	// booking ni notification.
	confirmationService := publicbooking.NewConfirmationService(
		publicBookingRepo,
		publicBookingRepo,
		publicAvailabilityService,
		catalog.NewManualBookingCatalog(catalogService, assignmentService),
		publicBookingRepo,
		booking.NewPublicAppointmentAdapter(bookingRepo),
		selectConfirmationEmailSender(cfg, logger),
		clock.System{},
		cfg.PublicWebBaseURL,
	)
	confirmPublicAppointmentHandler := publicbookinghttpapi.NewConfirmPublicAppointmentHandler(confirmationService, logger)
	router.Post("/api/v1/public/businesses/{slug}/services/{serviceId}/professionals/{professionalId}/appointments", confirmPublicAppointmentHandler.ServeHTTP)

	// Nava Nexos crea citas en nombre del cliente (servidor a servidor). Mismo caso de
	// uso que la reserva pública, con origen `nexos`, contacto de al menos un dato y la
	// clave de idempotencia recordada 24 h. Se protege con la firma HMAC de Nexos y con
	// el vínculo por negocio (nexos_business_link). Sin APP_NEXOS_SERVICE_SECRET la ruta
	// no existe.
	if cfg.NexosIntegrationEnabled() {
		confirmationService.WithNexos(booking.NewNexosAppointmentAdapter(bookingRepo))
		addressTokens, err := publicbooking.NewAddressTokens(hmacSecret, clock.System{})
		if err != nil {
			logger.Error("no se pudieron preparar los tokens de dirección", "error", err)
			os.Exit(1)
		}
		confirmationService.WithAddressTokens(addressTokens)
		nexosGate := nexosaccess.NewGate(publicBookingRepo, nexosaccesspostgres.NewLinkRepository(db))
		nexosOnly := router.With(
			nexosaccesshttpapi.RequireSignature(cfg.NexosServiceSecret, clock.System{}),
			nexosaccesshttpapi.RequireLinkedBusiness(nexosGate, "slug", logger),
		)
		nexosOnly.Post("/api/v1/integrations/nexos/businesses/{slug}/appointments",
			publicbookinghttpapi.NewCreateNexosAppointmentHandler(confirmationService, logger).ServeHTTP)
		homeAddressService := publicbooking.NewHomeAddressService(publicBookingRepo, publicBookingRepo,
			newHomeAddressFinder(geocoder), addressTokens, clock.System{})
		nexosOnly.Post("/api/v1/integrations/nexos/businesses/{slug}/home-address",
			publicbookinghttpapi.NewNexosHomeAddressHandler(homeAddressService, logger).ServeHTTP)
	} else {
		logger.Info("integración de Nexos desactivada: APP_NEXOS_SERVICE_SECRET no está definido")
	}

	// HU-098: lectura del turno del cliente por el token de acceso que
	// HU-097 ya emite. customeraccess tiene su propio adaptador postgres
	// (no reutiliza bookingRepo ni publicBookingRepo): consulta
	// appointment_access_token/appointment/professional/business directamente,
	// sin importar booking ni publicbooking (mismo criterio de
	// independencia entre módulos que el resto de cmd/api).
	//
	// HU-099: la cancelación del cliente (T5) resuelve el mismo token en
	// customeraccess y delega en booking mediante
	// booking.NewCustomerAppointmentCancellerAdapter (booking es dueño de la
	// transacción, la política y el historial). El versionToken de la lectura
	// usa booking.EncodeVersionToken, el mismo cálculo que valida booking.
	//
	// HU-104 (DEC-178): la reprogramación del cliente sigue el mismo camino que
	// la cancelación. booking es dueño de la transacción, el plazo, el límite y
	// el historial; las franjas salen del MISMO AvailabilityService de HU-094
	// (publicAvailabilityService satisface booking.RescheduleSlotsPort), así que
	// el cliente nunca puede elegir una hora que la reserva pública no ofrecería.
	cancelByCustomerService := booking.NewCancelAppointmentByCustomerService(bookingRepo, clock.System{}.Now)
	rescheduleByCustomerService := booking.NewRescheduleAppointmentByCustomerService(bookingRepo, publicAvailabilityService, clock.System{}.Now)
	customerAppointmentService := customeraccess.NewService(
		customeraccesspostgres.New(db),
		customeraccess.WithVersionTokens(booking.EncodeVersionToken),
		customeraccess.WithCanceller(booking.NewCustomerAppointmentCancellerAdapter(cancelByCustomerService)),
		customeraccess.WithRescheduler(
			booking.NewCustomerAppointmentReschedulerAdapter(rescheduleByCustomerService),
			booking.CustomerRescheduleRemaining,
		),
		customeraccess.WithSelfCancellationRule(booking.CustomerSelfCancellationBlocked),
	)
	getCustomerAppointmentHandler := customeraccesshttpapi.NewGetAppointmentHandler(customerAppointmentService)
	router.Get("/api/v1/customer/appointments/{token}", getCustomerAppointmentHandler.ServeHTTP)
	router.Post("/api/v1/customer/appointments/{token}/cancel", customeraccesshttpapi.NewCancelAppointmentHandler(customerAppointmentService).ServeHTTP)
	router.Get("/api/v1/customer/appointments/{token}/reschedule-slots", customeraccesshttpapi.NewListRescheduleSlotsHandler(customerAppointmentService).ServeHTTP)
	router.Post("/api/v1/customer/appointments/{token}/reschedule", customeraccesshttpapi.NewRescheduleAppointmentHandler(customerAppointmentService).ServeHTTP)

	// HU-105 (DEC-178): acceso al turno con un código de un solo uso, para quien no
	// tiene el enlace del correo. Públicas y sin sesión; el límite por contacto y por
	// IP vive en la base y el envío corre en segundo plano.
	customerAccessSender := selectCustomerAccessCodeSender(cfg, logger)
	customerAccessRepo := customeraccesspostgres.NewAccessRepository(db)
	customerAccessService := customeraccess.NewAccessService(
		customerAccessRepo,
		customerAccessSender,
		customeraccess.CryptoCodeGenerator{},
		clock.System{},
		hmacSecret,
		logger,
	)
	router.Post("/api/v1/public/businesses/{slug}/customer-access/challenge",
		customeraccesshttpapi.NewRequestAccessCodeHandler(customerAccessService, trustedProxies).ServeHTTP)
	router.Post("/api/v1/public/businesses/{slug}/customer-access/verify",
		customeraccesshttpapi.NewVerifyAccessCodeHandler(customerAccessService).ServeHTTP)

	// HU-106 (DEC-179): Odin, desde WhatsApp, encuentra el turno del cliente por su
	// teléfono y pide un código atado a ese turno para que el cliente cancele o
	// reprograme. La verificación del código es pública (la hace la persona en la
	// página); la búsqueda y la solicitud son del servicio y exigen su secreto. Sin
	// APP_ODIN_SERVICE_TOKEN esas dos rutas no existen. Las reglas de cancelar y de
	// reprogramar son las de booking, inyectadas para no importarlo (CA-002-06).
	refService := customeraccess.NewRefService(
		customerAccessRepo,
		customerAccessSender,
		customeraccess.CryptoCodeGenerator{},
		clock.System{},
		hmacSecret,
		customeraccess.ChangePolicy{
			CanCancel: func(startsAt, now time.Time, deadlineMinutes int, lateAllowed bool, self customeraccess.SelfService) bool {
				policy := booking.CustomerCancellationPolicy{
					DeadlineMinutes: deadlineMinutes, LateClientAllowed: lateAllowed,
					SelfCancelDisabled: !self.CancellationAllowed, ClientLimit: self.CancellationLimit, RecentByCustomer: self.RecentCancellations,
				}
				return policy.Evaluate(startsAt, now, "") == nil
			},
			CanReschedule: func(startsAt, now time.Time, deadlineMinutes, customerReschedules int, limit *int) bool {
				policy := booking.CustomerReschedulePolicy{DeadlineMinutes: deadlineMinutes}
				return policy.Evaluate(startsAt, now) == nil && booking.EvaluateCustomerRescheduleCount(customerReschedules, limit) == nil
			},
		},
		cfg.MetaWhatsAppConfigured(),
		logger,
	)
	router.Post("/api/v1/public/businesses/{slug}/customer-access/verify-ref",
		customeraccesshttpapi.NewVerifyRefHandler(refService).ServeHTTP)
	if cfg.OdinIntegrationEnabled() {
		odinOnly := router.With(customeraccesshttpapi.RequireServiceToken(cfg.OdinServiceToken))
		odinLookup := customeraccesshttpapi.NewOdinLookupHandler(refService).ServeHTTP
		odinChallenge := customeraccesshttpapi.NewOdinChallengeHandler(refService, cfg.PublicWebBaseURL).ServeHTTP
		odinOnly.Post("/api/v1/integrations/odin/businesses/{slug}/customer-appointments/lookup", odinLookup)
		odinOnly.Post("/api/v1/integrations/odin/businesses/{slug}/customer-access/challenge", odinChallenge)
	} else {
		logger.Info("integración de Odin desactivada: APP_ODIN_SERVICE_TOKEN no está definido")
	}

	// HU-100 (DEC-128): reseñas internas por profesional. Crear (cliente, por el token
	// del enlace), listar las visibles (público) y moderar (panel) comparten un
	// único servicio; el promedio y el total del profesional lo calculan staff y
	// publicbooking en su propia consulta.
	reviewService := reviews.NewService(reviewspostgres.New(db))
	router.Post("/api/v1/customer/appointments/{token}/review", reviewshttpapi.NewCreateReviewHandler(reviewService).ServeHTTP)
	router.Get("/api/v1/public/businesses/{slug}/professionals/{professionalId}/reviews", reviewshttpapi.NewListPublicReviewsHandler(reviewService).ServeHTTP)
	private.Get("/professionals/{professionalId}/reviews", reviewshttpapi.NewListReviewsHandler(reviewService).ServeHTTP)
	private.Patch("/professionals/{professionalId}/reviews/{reviewId}", reviewshttpapi.NewUpdateReviewHandler(reviewService).ServeHTTP)

	manualBookingService := booking.NewManualBookingService(
		bookingRepo,
		catalog.NewManualBookingCatalog(catalogService, assignmentService),
		schedule.NewManualBookingBlocks(scheduleService),
		shops.NewTimezoneLookup(shopService),
	)
	createManualAppointmentHandler := bookinghttpapi.NewCreateManualAppointmentHandler(manualBookingService)
	private.Post("/appointments", createManualAppointmentHandler.ServeHTTP)

	// HU-062: agenda diaria de un único profesional (DEC-074/DEC-075). Mismo
	// criterio de colaboración por puerto pequeño que ManualBookingService:
	// AgendaService solo conoce staff.NewProfessionalLookup(staffService) y
	// shops.NewTimezoneLookup(shopService), nunca los paquetes staff/shops.
	agendaService := booking.NewAgendaService(
		bookingRepo,
		staff.NewProfessionalLookup(staffService),
		shops.NewTimezoneLookup(shopService),
		clock.System{},
	)
	listDailyAgendaHandler := bookinghttpapi.NewListDailyAgendaHandler(agendaService)
	private.Get("/professionals/{professionalId}/appointments/daily-agenda", listDailyAgendaHandler.ServeHTTP)

	// #717: inicios libres para registrar un turno manual. Las franjas salen del
	// MISMO AvailabilityService de HU-094 (publicAvailabilityService satisface
	// booking.ManualSlotsPort, igual que RescheduleSlotsPort), sin la
	// anticipación mínima ni la ventana máxima de la reserva (RN-DIS-04); la
	// asignación se verifica con el mismo adaptador de catálogo que HU-061.
	// bookingRepo lee el turno que se reprograma para excluirlo (#776).
	manualAvailabilityService := booking.NewManualAvailabilityService(
		catalog.NewManualBookingCatalog(catalogService, assignmentService),
		publicAvailabilityService,
		bookingRepo,
	)
	private.Get("/professionals/{professionalId}/services/{serviceId}/availability",
		bookinghttpapi.NewListManualAvailabilityHandler(manualAvailabilityService).ServeHTTP)

	// HU-064: detalle e historial de un turno. Mismo criterio de
	// colaboración por puerto pequeño que ManualBookingService/AgendaService:
	// DetailService solo conoce staff.NewProfessionalNameLookup(staffService) y
	// auth.NewStaffActorNameLookup(authpostgres.New(db)), nunca los paquetes
	// staff/auth. authpostgres.New(db) es una instancia propia, igual que
	// loginService/sessionService construyen la suya (auth/postgres.New es
	// un envoltorio liviano sobre el mismo *database.DB compartido).
	detailService := booking.NewDetailService(
		bookingRepo,
		staff.NewProfessionalNameLookup(staffService),
		auth.NewStaffActorNameLookup(authpostgres.New(db)),
	)
	getAppointmentDetailHandler := bookinghttpapi.NewGetAppointmentDetailHandler(detailService)
	listAppointmentHistoryHandler := bookinghttpapi.NewListAppointmentHistoryHandler(detailService)
	private.Get("/appointments/{appointmentId}", getAppointmentDetailHandler.ServeHTTP)
	private.Get("/appointments/{appointmentId}/history", listAppointmentHistoryHandler.ServeHTTP)

	// HU-065: reprogramación auditada (T2, DEC-076). Mismo criterio de
	// colaboración por puerto pequeño que ManualBookingService/AgendaService:
	// RescheduleService solo conoce schedule.NewManualBookingBlocks(scheduleService)
	// y shops.NewTimezoneLookup(shopService), nunca los paquetes
	// schedule/shops.
	rescheduleService := booking.NewRescheduleService(
		bookingRepo,
		schedule.NewManualBookingBlocks(scheduleService),
		shops.NewTimezoneLookup(shopService),
		clock.System{},
	)
	rescheduleAppointmentHandler := bookinghttpapi.NewRescheduleAppointmentHandler(rescheduleService)
	private.Post("/appointments/{appointmentId}/reschedule", rescheduleAppointmentHandler.ServeHTTP)

	// HU-066: cancelación auditada por el profesional (T6). Sin colaboradores
	// externos: T6 no tiene ventana temporal ni interseca con
	// blocks/timezone (a diferencia de T2).
	cancelAppointmentByProfessionalService := booking.NewCancelAppointmentByProfessionalService(bookingRepo)
	cancelAppointmentByProfessionalHandler := bookinghttpapi.NewCancelAppointmentByProfessionalHandler(cancelAppointmentByProfessionalService)
	private.Post("/appointments/{appointmentId}/cancel", cancelAppointmentByProfessionalHandler.ServeHTTP)

	// HU-067: cierre manual como atendido (T4 manual) o no asistió (T7).
	// Mismo criterio que CancelAppointmentByProfessionalService: sin
	// colaboradores externos, solo el reloj del sistema inyectado
	// (clock.System{}, mismo criterio que AgendaService/RescheduleService)
	// para resolver la frontera de starts_at (CA-067-03).
	completeAppointmentService := booking.NewCompleteAppointmentService(bookingRepo, clock.System{})
	completeAppointmentHandler := bookinghttpapi.NewCompleteAppointmentHandler(completeAppointmentService)
	private.Post("/appointments/{appointmentId}/complete", completeAppointmentHandler.ServeHTTP)

	markAppointmentNoShowService := booking.NewMarkNoShowService(bookingRepo, clock.System{})
	markAppointmentNoShowHandler := bookinghttpapi.NewMarkAppointmentNoShowHandler(markAppointmentNoShowService)
	private.Post("/appointments/{appointmentId}/no-show", markAppointmentNoShowHandler.ServeHTTP)

	// HU-068: corrección auditada de un resultado terminal (T8). Mismo
	// criterio que CompleteAppointmentService/MarkNoShowService: solo el
	// reloj del sistema inyectado, necesario para revalidar la frontera de
	// starts_at cuando la corrección vuelve a ocupar agenda (CA-068-04).
	correctAppointmentStatusService := booking.NewCorrectAppointmentStatusService(bookingRepo, clock.System{})
	correctAppointmentStatusHandler := bookinghttpapi.NewCorrectAppointmentStatusHandler(correctAppointmentStatusService)
	private.Post("/appointments/{appointmentId}/correct-status", correctAppointmentStatusHandler.ServeHTTP)

	// HU-008 (DEC-063-066): recuperación de acceso con código de un solo
	// uso. selectRecoverySender concentra la matriz de selección (dual /
	// correo único local-test / marcador), ver su documentación.
	recoverySender := selectRecoverySender(cfg, logger)
	if capturePath := os.Getenv("APP_RECOVERY_CAPTURE_FILE"); capturePath != "" {
		// Mismo doble candado de entorno que APP_PHONE_CHALLENGE_CAPTURE_FILE
		// de HU-007: la captura en claro NUNCA puede activarse fuera de
		// local/test, sin importar qué valor llegue por variable de entorno
		// en un despliegue real.
		if cfg.Environment != "local" && cfg.Environment != "test" {
			return nil, errors.New(
				"auth: APP_RECOVERY_CAPTURE_FILE solo puede usarse en local/test (uso exclusivo de pruebas de sistema)")
		}
		recoverySender = auth.NewCapturingRecoveryCodeSender(recoverySender, capturePath)
		whatsAppOTPProvider = auth.NewCapturingWhatsAppOTPProvider(whatsAppOTPProvider, capturePath)
	}
	recoveryService := auth.NewRecoveryServiceWithWhatsAppOTPProvider(
		authpostgres.NewRecoveryRepository(db),
		auth.NewCryptoPhoneCodeGenerator(),
		auth.NewCryptoTokenGenerator(),
		recoverySender,
		whatsAppOTPProvider,
		auth.NewArgon2Hasher(),
		auth.RecoveryConfig{
			CodeExpiresSeconds:       cfg.RecoveryCodeExpiresSeconds,
			CodeMaxAttempts:          cfg.RecoveryCodeMaxAttempts,
			ResendCooldownSeconds:    cfg.RecoveryResendCooldownSeconds,
			ResendWindowSeconds:      cfg.RecoveryResendWindowSeconds,
			ResendMaxPerWindow:       cfg.RecoveryResendMaxPerWindow,
			ResetTokenExpiresSeconds: cfg.RecoveryResetTokenExpiresSeconds,
		},
		hmacSecret,
	)
	recoveryRequestHandler := authhttpapi.NewRecoveryRequestHandler(recoveryService, logger)
	recoveryVerifyHandler := authhttpapi.NewRecoveryVerifyHandler(recoveryService)
	recoveryResetPasswordHandler := authhttpapi.NewRecoveryResetPasswordHandler(recoveryService)
	router.Post("/api/v1/public/auth/recovery/request", recoveryRequestHandler.ServeHTTP)
	router.Post("/api/v1/public/auth/recovery/verify", recoveryVerifyHandler.ServeHTTP)
	router.Post("/api/v1/public/auth/recovery/reset-password", recoveryResetPasswordHandler.ServeHTTP)

	// DEC-126: webhook de Meta WhatsApp. Sin APP_META_WEBHOOK_VERIFY_TOKEN y
	// APP_META_APP_SECRET la ruta no existe (404 uniforme).
	if cfg.MetaWebhookEnabled() {
		metaWebhookHandler := notificationhttpapi.NewMetaWebhookHandler(
			notification.NewMetaWebhookService(
				notificationpostgres.NewWhatsAppEventRepository(db),
				cfg.MetaWhatsAppPhoneNumberID, hmacSecret, logger,
			),
			cfg.MetaWebhookVerifyToken, cfg.MetaAppSecret, logger,
		)
		router.Get("/api/v1/public/webhooks/meta/whatsapp", metaWebhookHandler.Verify)
		router.Post("/api/v1/public/webhooks/meta/whatsapp", metaWebhookHandler.Receive)
	}

	return router, nil
}

// selectChallengeEmailSender elige cómo se entrega por correo el código del reto
// de acceso (DEC-139): Resend si está configurado por completo; si no, un
// marcador que solo deja constancia en el log, sin correo ni código.
func selectChallengeEmailSender(cfg config.Config, logger *slog.Logger) auth.ChallengeEmailSender {
	if cfg.ResendAPIKey != "" && cfg.ResendFromAddress != "" {
		return notification.NewResendLoginChallengeEmailSender(notification.ResendEmailConfig{
			APIKey:      cfg.ResendAPIKey,
			FromAddress: cfg.ResendFromAddress,
		}, nil)
	}
	return auth.NewLoggingChallengeEmailSender(logger)
}

// selectCustomerAccessCodeSender elige cómo se entrega el código con el que el
// cliente entra a su turno (HU-105): correo por Resend y WhatsApp por Meta, cada
// uno solo si está configurado por completo. Sin ninguno de los dos (local/test),
// un marcador que solo deja constancia del canal, sin destinatario ni código.
func selectCustomerAccessCodeSender(cfg config.Config, logger *slog.Logger) customeraccess.AccessCodeSender {
	resendComplete := cfg.ResendAPIKey != "" && cfg.ResendFromAddress != ""
	if !resendComplete && !cfg.MetaWhatsAppConfigured() {
		return notification.NewLoggingCustomerAccessCodeSender(logger)
	}

	var whatsappPort interface {
		Send(ctx context.Context, phoneE164, code string) error
	}
	if cfg.MetaWhatsAppConfigured() {
		whatsappPort = notification.NewMetaWhatsAppSender(notification.MetaWhatsAppConfig{
			APIVersion:     cfg.MetaWhatsAppAPIVersion,
			PhoneNumberID:  cfg.MetaWhatsAppPhoneNumberID,
			AccessToken:    cfg.MetaWhatsAppAccessToken,
			Mode:           notification.MetaWhatsAppMode(cfg.MetaWhatsAppMode),
			TemplateName:   cfg.MetaWhatsAppCustomerCodeTemplateName,
			LanguageCode:   cfg.MetaWhatsAppCustomerCodeLanguageCode,
			TestRecipients: cfg.MetaWhatsAppTestRecipients,
			Logger:         logger,
		}, nil)
	}
	return notification.NewCustomerAccessCodeSender(notification.ResendEmailConfig{
		APIKey:           cfg.ResendAPIKey,
		FromAddress:      cfg.ResendFromAddress,
		PublicWebBaseURL: cfg.PublicWebBaseURL,
	}, whatsappPort, nil)
}

// selectSignupCodeSender elige cómo se entrega el código del registro por invitación (DEC-201):
// correo por Resend y WhatsApp por Meta —la plantilla de autenticación del código de acceso—, cada uno
// solo si está configurado por completo. Devuelve también si WhatsApp está disponible, para que la
// pantalla solo lo ofrezca entonces. Sin ninguno (local/test) solo deja constancia del canal. Con
// APP_SIGNUP_CODE_CAPTURE_FILE (únicamente local/test) el código también se guarda en un archivo para
// la verificación visual, y WhatsApp se ofrece aunque no haya Meta.
func selectSignupCodeSender(cfg config.Config, logger *slog.Logger) (signup.CodeSender, bool, error) {
	resendComplete := cfg.ResendAPIKey != "" && cfg.ResendFromAddress != ""
	whatsapp := cfg.MetaWhatsAppConfigured()

	var sender signup.CodeSender = notification.NewLoggingSignupCodeSender(logger)
	if resendComplete || whatsapp {
		var whatsappPort interface {
			Send(ctx context.Context, phoneE164, code string) error
		}
		if whatsapp {
			whatsappPort = notification.NewMetaWhatsAppSender(notification.MetaWhatsAppConfig{
				APIVersion:     cfg.MetaWhatsAppAPIVersion,
				PhoneNumberID:  cfg.MetaWhatsAppPhoneNumberID,
				AccessToken:    cfg.MetaWhatsAppAccessToken,
				Mode:           notification.MetaWhatsAppMode(cfg.MetaWhatsAppMode),
				TemplateName:   cfg.MetaWhatsAppCustomerCodeTemplateName,
				LanguageCode:   cfg.MetaWhatsAppCustomerCodeLanguageCode,
				TestRecipients: cfg.MetaWhatsAppTestRecipients,
				Logger:         logger,
			}, nil)
		}
		sender = notification.NewSignupCodeSender(notification.ResendEmailConfig{
			APIKey:           cfg.ResendAPIKey,
			FromAddress:      cfg.ResendFromAddress,
			PublicWebBaseURL: cfg.PublicWebBaseURL,
		}, whatsappPort, nil)
	}
	if capturePath := os.Getenv("APP_SIGNUP_CODE_CAPTURE_FILE"); capturePath != "" {
		// Doble candado de entorno: la captura del código en claro NUNCA se activa fuera de local/test.
		if cfg.Environment != "local" && cfg.Environment != "test" {
			return nil, false, errors.New("signup: APP_SIGNUP_CODE_CAPTURE_FILE solo puede usarse en local/test (uso exclusivo de verificación visual y e2e)")
		}
		return signup.NewCapturingCodeSender(sender, capturePath), true, nil
	}
	return sender, whatsapp, nil
}

// selectRecoverySender selects the email-only delivery path. WhatsApp OTP
// delivery belongs exclusively to WhatsAppOTPProvider, so this function never
// constructs a second Meta client for the same request.
func selectRecoverySender(cfg config.Config, logger *slog.Logger) auth.RecoveryCodeSender {
	resendComplete := cfg.ResendAPIKey != "" && cfg.ResendFromAddress != ""
	emailOnlyAllowed := cfg.Environment == "local" || cfg.Environment == "test"

	switch {
	case resendComplete && (emailOnlyAllowed || cfg.MetaWhatsAppConfigured()):
		return notification.NewEmailOnlyRecoverySender(
			notification.NewResendEmailSender(notification.ResendEmailConfig{
				APIKey:      cfg.ResendAPIKey,
				FromAddress: cfg.ResendFromAddress,
				Subject:     cfg.ResendSubject,
			}, nil),
		)
	default:
		return auth.NewLoggingRecoveryCodeSender(logger)
	}
}

// selectConfirmationEmailSender decide qué publicbooking.ConfirmationEmailPort
// usa HU-097 (DEC-091): el adaptador real de Resend cuando las credenciales
// están completas (cualquier ambiente), o un marcador de posición que solo
// registra en el log en su ausencia (típicamente local/test, mismo
// criterio que selectRecoverySender). A diferencia de selectRecoverySender,
// no hay remitente dual: DEC-091 fija Resend como único proveedor para el
// correo de confirmación.
func selectConfirmationEmailSender(cfg config.Config, logger *slog.Logger) publicbooking.ConfirmationEmailPort {
	if cfg.ResendAPIKey != "" && cfg.ResendFromAddress != "" {
		return notification.NewResendConfirmationEmailSender(notification.ResendConfirmationEmailConfig{
			APIKey:           cfg.ResendAPIKey,
			FromAddress:      cfg.ResendFromAddress,
			PublicWebBaseURL: cfg.PublicWebBaseURL,
		}, nil)
	}
	return notification.NewLoggingConfirmationEmailSender(logger)
}

// selectWhatsAppOTPProvider is the sole provider switch. Auth and HTTP only
// receive its port. Without Meta credentials (local/test only, enforced by
// config) the code is logged instead of sent.
func selectWhatsAppOTPProvider(cfg config.Config, logger *slog.Logger, secret []byte) auth.WhatsAppOTPProvider {
	if cfg.MetaWhatsAppConfigured() {
		if cfg.MetaWhatsAppMode == "text" && cfg.Environment != "local" && cfg.Environment != "test" {
			logger.Warn("whatsapp en modo texto: solo llega a quien escribió al número en las últimas 24 horas (DEC-124)")
		}
		return notification.NewMetaWhatsAppOTPProvider(notification.NewMetaWhatsAppSender(notification.MetaWhatsAppConfig{
			APIVersion:     cfg.MetaWhatsAppAPIVersion,
			PhoneNumberID:  cfg.MetaWhatsAppPhoneNumberID,
			AccessToken:    cfg.MetaWhatsAppAccessToken,
			Mode:           notification.MetaWhatsAppMode(cfg.MetaWhatsAppMode),
			TemplateName:   cfg.MetaWhatsAppTemplateName,
			LanguageCode:   cfg.MetaWhatsAppLanguageCode,
			TestRecipients: cfg.MetaWhatsAppTestRecipients,
			Logger:         logger,
		}, nil), auth.NewCryptoPhoneCodeGenerator(), secret)
	}
	return auth.NewLocalWhatsAppOTPProvider(auth.NewCryptoPhoneCodeGenerator(), auth.NewLoggingPhoneCodeSender(logger), secret)
}

// signupGeocoder adapta el geocodificador de shops al puerto del registro (DEC-202): el módulo signup
// no importa a shops, así que se traducen el punto y los dos errores conocidos.
type signupGeocoder struct{ inner shops.Geocoder }

// newSignupGeocoder devuelve nil si no hay geocodificador (producción sin clave): el registro del
// independiente con una dirección responde entonces que no pudo verificarla, como Configuración.
func newSignupGeocoder(g shops.Geocoder) signup.Geocoder {
	if g == nil {
		return nil
	}
	return signupGeocoder{inner: g}
}

func (g signupGeocoder) Geocode(ctx context.Context, address string) (signup.Point, error) {
	p, err := g.inner.Geocode(ctx, address)
	switch {
	case err == nil:
		return signup.Point{Latitude: p.Latitude, Longitude: p.Longitude}, nil
	case errors.Is(err, shops.ErrAddressUnresolvable):
		return signup.Point{}, signup.ErrAddressUnresolvable
	case errors.Is(err, shops.ErrGeocoderUnavailable):
		return signup.Point{}, signup.ErrGeocoderUnavailable
	default:
		return signup.Point{}, err
	}
}

// placeFinder es lo que ofrecen los geocodificadores de shops para un domicilio.
type placeFinder interface {
	FindPlace(ctx context.Context, address string, near *shops.Coordinates) (shopsgoogle.Place, error)
}

// homeAddressFinder adapta ese buscador al puerto de publicbooking (#915).
type homeAddressFinder struct{ inner placeFinder }

// newHomeAddressFinder devuelve nil si no hay geocodificador: la búsqueda responde
// que no está disponible.
func newHomeAddressFinder(g shops.Geocoder) publicbooking.HomeAddressFinder {
	finder, ok := g.(placeFinder)
	if !ok {
		return nil
	}
	return homeAddressFinder{inner: finder}
}

func (f homeAddressFinder) FindHomeAddress(ctx context.Context, address string, near *publicbooking.AddressPoint) (publicbooking.FoundAddress, error) {
	var bias *shops.Coordinates
	if near != nil {
		bias = &shops.Coordinates{Latitude: near.Latitude, Longitude: near.Longitude}
	}
	place, err := f.inner.FindPlace(ctx, address, bias)
	switch {
	case errors.Is(err, shops.ErrAddressUnresolvable):
		return publicbooking.FoundAddress{}, publicbooking.ErrHomeAddressNotFound
	case errors.Is(err, shops.ErrGeocoderUnavailable):
		return publicbooking.FoundAddress{}, publicbooking.ErrHomeAddressLookupUnavailable
	case err != nil:
		return publicbooking.FoundAddress{}, err
	}
	return publicbooking.FoundAddress{
		Formatted: place.Formatted,
		City:      place.City,
		Point:     publicbooking.AddressPoint{Latitude: place.Point.Latitude, Longitude: place.Point.Longitude},
	}, nil
}

// buildGeocoder elige el geocodificador de direcciones (DEC-130): el real de
// Google si hay GOOGLE_MAPS_API_KEY; en local y test, sin clave, uno simulado
// determinista para poder ver y probar la ubicación sin credenciales; en
// cualquier otro ambiente sin clave, ninguno, y guardar una dirección nueva
// responde que la verificación no está disponible.
func buildGeocoder(logger *slog.Logger, cfg config.Config) shops.Geocoder {
	switch {
	case cfg.GoogleMapsAPIKey != "":
		return shopsgoogle.New(shopsgoogle.Config{APIKey: cfg.GoogleMapsAPIKey, Logger: logger})
	case cfg.Environment == "local" || cfg.Environment == "test":
		logger.Warn("shops.geocode.simulado",
			"detail", "sin GOOGLE_MAPS_API_KEY: las direcciones se geocodifican con un punto simulado cerca de Bogotá")
		return shopsgoogle.Simulated{}
	default:
		logger.Warn("shops.geocode.sin_clave",
			"detail", "sin GOOGLE_MAPS_API_KEY: no se pueden verificar direcciones nuevas")
		return nil
	}
}

// buildGoogleReviewsProvider elige el proveedor de reseñas de Google (DEC-129):
// el real si hay GOOGLE_MAPS_API_KEY (la misma clave de servidor de HU-102, con
// Places API (New) habilitada); en local y test, sin clave, uno simulado para
// poder ver la sección sin credenciales; en cualquier otro ambiente sin clave,
// ninguno, y la integración queda desactivada: la reserva pública no muestra
// reseñas de Google ni lo trata como un error.
func buildGoogleReviewsProvider(logger *slog.Logger, cfg config.Config) publicbooking.GoogleReviewsProvider {
	switch {
	case cfg.GoogleMapsAPIKey != "":
		return publicbookinggoogle.New(publicbookinggoogle.Config{APIKey: cfg.GoogleMapsAPIKey})
	case cfg.Environment == "local" || cfg.Environment == "test":
		logger.Warn("publicbooking.google_reviews.simulado",
			"detail", "sin GOOGLE_MAPS_API_KEY: las reseñas de Google son una ficha ficticia")
		return publicbookinggoogle.Simulated{}
	default:
		logger.Warn("publicbooking.google_reviews.sin_clave",
			"detail", "sin GOOGLE_MAPS_API_KEY: las reseñas de Google quedan desactivadas")
		return nil
	}
}

// newGoogleCalendarProvider construye el adaptador real de Google. Es una
// variable solo para que las pruebas de integración apunten a un Google falso;
// ningún código de producción la reasigna.
var newGoogleCalendarProvider = func(cfg config.Config) googlecalendar.OAuthProvider {
	return googlecalendargoogle.New(googlecalendargoogle.Config{
		ClientID:     cfg.GoogleCalendarClientID,
		ClientSecret: cfg.GoogleCalendarClientSecret,
		RedirectURL:  cfg.GoogleCalendarRedirectURI,
	})
}

// buildGoogleCalendarService arma el módulo de la integración con Google
// Calendar (DEC-099, DEC-102). Con las credenciales ausentes devuelve un
// servicio DESACTIVADO —sin proveedor ni cifrador— para que el resto del
// producto funcione y las rutas respondan que no está disponible; una
// configuración presente pero mal formada ya falló en config.Load.
func buildGoogleCalendarService(db *database.DB, logger *slog.Logger, cfg config.Config) (*googlecalendar.Service, error) {
	deps := googlecalendar.Deps{
		Repo:   googlecalendarpostgres.New(db),
		Clock:  clock.System{},
		Logger: logger,
	}
	if cfg.GoogleCalendarPartiallyConfigured() {
		logger.Warn("google_calendar.config.incomplete",
			"detail", "faltan variables GOOGLE_CALENDAR_*; la integración queda desactivada")
	}
	if cfg.GoogleCalendarEnabled() {
		cipher, err := googlecalendar.NewCipherFromKeys(cfg.GoogleCalendarTokenKeyID,
			cfg.GoogleCalendarTokenEncryptionKey, cfg.GoogleCalendarPreviousKeys)
		if err != nil {
			return nil, errors.New("googlecalendar: fallo al iniciar el cifrador")
		}
		deps.Cipher = cipher
		deps.Provider = newGoogleCalendarProvider(cfg)
	}
	return googlecalendar.NewService(deps), nil
}

// signupLimiter adapta el contador por IP del login al límite del registro: pasada la cuota la
// respuesta es un 429 con Retry-After, no el reto de acceso por teléfono.
type signupLimiter struct{ throttle *auth.ThrottleService }

func (l signupLimiter) Check(ctx context.Context, rawIP string) error {
	err := l.throttle.Check(ctx, rawIP)
	if appErr, ok := apperr.As(err); ok && appErr.Kind == apperr.KindChallengeRequired {
		return apperr.RateLimited("Demasiados intentos. Espera unos minutos e inténtalo de nuevo.", appErr.RetryAfterSeconds)
	}
	return err
}
