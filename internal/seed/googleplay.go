package seed

import (
	"fmt"
	"time"

	"github.com/johnnycube/archivist/internal/domain"
)

// googlePlayStore is the Play Store's own folder of the Takeout: an app that is
// bought is an order, a purchase, in the library and installed.
func googlePlayStore(g *gen, base func(string, domain.Category, time.Time) domain.Event) {
	const device = "Google Pixel 7"
	add := func(kind string, cat domain.Category, at time.Time, title, body string, metadata map[string]any) {
		ev := base("google.play."+kind, cat, at)
		ev.ExternalID = fmt.Sprintf("g.play.%s:%s", kind, short(at.String()+title))
		if id, ok := metadata["orderId"].(string); ok {
			ev.ExternalID = "g.play.order:" + id
		}
		ev.Title, ev.Body, ev.Metadata = title, body, metadata
		g.add(ev)
	}
	for i, app := range []struct{ name, price, review string }{
		{"Kilometre Club", "€4.99", "Counts every metre. The widget could be larger."},
		{"Slow Loaf Timer", "€2.49", "Does one thing, and my bread thanks it."},
		{"Bean Counter", "€1.99", ""},
		{"Table Talk Companion", "€7.99", ""},
	} {
		at := g.sinceBefore(2019, 60)
		add("order", domain.CategoryOther, at, "Ordered "+app.name, "", map[string]any{
			"orderId": fmt.Sprintf("GPA.%04d-%04d-%04d-%05d", 3300+i, g.between(1000, 9999), g.between(1000, 9999), g.between(10000, 99999)), "lineItem.0.doc.title": app.name, "totalPrice": app.price,
		})
		add("purchase", domain.CategoryOther, at, "Bought "+app.name, "", map[string]any{"doc.documentType": "Android Apps", "invoicePrice": app.price, "userCountry": "DE"})
		add("library", domain.CategorySave, at.Add(time.Second), "Added "+app.name+" to the Google Play library", "", map[string]any{"doc.documentType": "Android Apps"})
		add("install", domain.CategoryOther, at.Add(time.Minute), "Installed "+app.name+" on "+device, "", map[string]any{"doc.documentType": "Android Apps", "deviceAttribute.deviceDisplayName": device})
		if app.review != "" {
			add("review", domain.CategoryContent, at.AddDate(0, 0, g.between(5, 50)), "Reviewed "+app.name, app.review, map[string]any{"document.documentType": "Android Apps", "starRating": "5"})
		}
	}
	add("subscription", domain.CategoryOther, time.Time{}, "Subscribed to Club Plus (Kilometre Club)", "", map[string]any{
		"doc.documentType": "Subscription", "pricing.0.price": "€1.99", "pricing.0.period.unit": "MONTH", "pricing.0.period.count": "1", "state": "ACTIVE",
	})
}
