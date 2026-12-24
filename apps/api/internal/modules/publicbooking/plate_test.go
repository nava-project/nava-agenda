package publicbooking

import (
	"slices"
	"testing"
)

func TestPlateDiffers(t *testing.T) {
	for _, tc := range []struct {
		asked, found string
		differs      bool
	}{
		// Casos de la prueba con la clave real (2026-12-24): Google cambió la placa.
		{"Calle 19 # 4-30, Soacha", "Cl. 19 # 1E-4, Soacha, Cundinamarca, Colombia", true},
		{"Avenida 6 Norte # 23-45, Cali", "Av. 6 Nte. # 23 Norte - 35, Cali, Valle del Cauca, Colombia", true},
		{"Calle 33 # 74-12, Laureles, Medellín", "Av. 33 #74, Medellín, Antioquia, Colombia", true},

		// La misma placa escrita de otra forma.
		{"Calle 45 # 13-08, Bogotá", "Cl. 45 #13-8, Bogotá, Colombia", false},
		{"Carrera 68A # 24-10", "Cra. 68a #24-10, Bogotá, Colombia", false},
		{"Carrera 68 A # 24-10", "Cra. 68A #24-10, Bogotá, Colombia", false},
		{"Calle 80 # 69-70, Bogotá", "Ac. 80 #69-70, Bogotá, Colombia", false},
		{"Avenida Calle 80 número 69-70", "Cl. 80 #69-70, Bogotá, Colombia", false},
		{"cl 63 9a 45 chapinero", "Cl. 63 #9A-45, Bogotá, Colombia", false},
		{"Carrera 7 # 71-21, apto 301, Chapinero", "Cra. 7 #71-21, Bogotá, Colombia", false},
		{"Apto 502 torre 2, Calle 116 # 18-45", "Cl. 116 #18-45, Bogotá, Colombia", false},
		{"Calle 26 Sur # 72-35, Kennedy", "Cl. 26 Sur #72-35, Bogotá, Colombia", false},
		{"Avenida Suba # 106-21", "Av. Suba #106-21, Bogotá, Colombia", false},
		{"Autopista Norte # 106-21", "Autopista Nte. #106-21, Bogotá, Colombia", false},

		// Otra vía, otro sector o sin placa que comprobar.
		{"Calle 7 # 71-21", "Cra. 7 #71-21, Bogotá, Colombia", true},
		{"Calle 26 Sur # 72-35", "Cl. 26 #72-35, Bogotá, Colombia", true},
		{"Calle 45 Bis # 13-08", "Cl. 45 #13-08, Bogotá, Colombia", true},
		{"Carrera 15 # 93-60", "Cra. 15 #93-6, Bogotá, Colombia", true},
	} {
		if got := plateDiffers(tc.asked, tc.found); got != tc.differs {
			t.Errorf("%q → %q: plateDiffers = %v (%+v | %+v)", tc.asked, tc.found, got, plateOf(tc.asked), plateOf(tc.found))
		}
	}
}

func TestMissingPlateParts(t *testing.T) {
	for _, tc := range []struct {
		text    string
		missing []string
	}{
		// Placas completas: pasan.
		{"Carrera 68A # 24-10", nil},
		{"Carrera 68 A # 24-10", nil},
		{"Calle 45 Bis # 13-08", nil},
		{"Calle 26 Sur # 72-35", nil},
		{"Conjunto Los Pinos, casa 12, Calle 10 # 5-20", nil},
		{"Calle 10 # 5-20 conjunto Los Pinos casa 12", nil},
		{"Cra 7 N 71-21 apto 301", nil},
		{"Cra 7 Nº 71-21", nil},
		{"Circular 4 # 70-20, Medellín", nil},
		{"cl 63 9a 45 chapinero", nil},
		{"Avenida Suba # 106-21", nil},
		{"Autopista Norte # 106-21", nil},
		{"Avenida 1 de Mayo # 30-20", nil},
		{"Av. 6 Nte. # 23 Norte - 35", nil},

		// Falta algún número.
		{"Carrera 7, Bogotá", []string{"cross", "house"}},
		{"Calle 10 # 20", []string{"house"}},
		{"Calle 10 con 20", []string{"house"}},
		{"Calle 10 con carrera 20", []string{"house"}},
		{"Cl. 10 & Cra. 20, Bogotá", []string{"house"}},
		{"Av. 33 #74, Medellín", []string{"house"}},
		{"Avenida Caracas # 45", []string{"house"}},
		{"Conjunto Los Pinos casa 12", []string{"street", "cross", "house"}},
		{"al lado del parque", []string{"street", "cross", "house"}},
	} {
		if got := missingPlateParts(tc.text); !slices.Equal(got, tc.missing) {
			t.Errorf("%q: faltan %v, se esperaba %v (%+v)", tc.text, got, tc.missing, plateOf(tc.text))
		}
	}
}
