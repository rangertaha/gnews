// SPDX-License-Identifier: MIT

package stopwords

import (
	"strings"
	"testing"
)

func TestDetect(t *testing.T) {
	cases := map[string]string{
		"en": "The city council voted on Tuesday to approve a sweeping new transit plan that will expand bus and rail service across the metropolitan area over the next decade.",
		"ru": "Это было очень важное событие для всех жителей города, и они говорили о нём весь день и всю ночь до утра, потому что никто не ожидал такого решения от городского совета.",
		"zh": "我们的城市今天宣布了一个新的交通计划，这个计划将会改变很多人的生活。市长说，这是我们这一代人最重要的决定之一。",
		"ja": "東京都は今日、新しい交通計画を発表しました。この計画は多くの人々の生活を変えることになるでしょう。知事は、これは私たちの世代で最も重要な決定の一つだと述べました。",
		"pt": "O conselho da cidade aprovou na terça-feira um novo plano de transporte que vai expandir o serviço de ônibus e trem em toda a região metropolitana na próxima década.",
		"it": "Il consiglio comunale ha approvato martedì un nuovo piano dei trasporti che amplierà il servizio di autobus e treni in tutta l'area metropolitana nel prossimo decennio.",
		"nl": "De gemeenteraad heeft dinsdag een nieuw vervoersplan goedgekeurd dat de bus- en treindiensten in de hele regio in het komende decennium zal uitbreiden.",
		"ar": "وافق مجلس المدينة يوم الثلاثاء على خطة نقل جديدة من شأنها توسيع خدمات الحافلات والقطارات في جميع أنحاء المنطقة الحضرية خلال العقد المقبل وهذا قرار مهم جدا لكل السكان",
		"pl": "Rada miasta zatwierdziła we wtorek nowy plan transportowy, który w ciągu najbliższej dekady rozszerzy usługi autobusowe i kolejowe w całym obszarze metropolitalnym.",
		"tr": "Belediye meclisi salı günü önümüzdeki on yıl içinde metropol bölgesindeki otobüs ve tren hizmetlerini genişletecek yeni bir ulaşım planını onayladı ve bu çok önemli bir karar oldu.",
		"fr": "Le conseil municipal a approuvé mardi un nouveau plan de transport qui va développer les services de bus et de train dans toute la région au cours de la prochaine décennie.",
		"es": "El ayuntamiento aprobó el martes un nuevo plan de transporte que ampliará los servicios de autobús y tren en toda el área metropolitana durante la próxima década.",
		"de": "Der Stadtrat hat am Dienstag einen neuen Verkehrsplan beschlossen, der die Bus- und Bahnverbindungen in der gesamten Region im nächsten Jahrzehnt ausbauen wird.",
	}
	for want, text := range cases {
		if got := Detect(strings.Repeat(text+" ", 2)); got != want {
			t.Errorf("Detect(%.30q) = %q, want %q", text, got, want)
		}
	}
	if got := Detect("Home News Sport"); got != "" {
		t.Errorf("too little text: got %q", got)
	}
}
