package spacemouse

import "slices"

// Vendor ids of the devices this package knows.
const (
	// Vendor3Dconnexion is 3Dconnexion's own USB vendor id.
	Vendor3Dconnexion = 0x256f
	// VendorLogitech is the id older devices carry, from when Logitech owned
	// the brand.
	VendorLogitech = 0x046d
)

// Product is a device model in the table.
type Product struct {
	VendorID, ProductID uint16
	Name                string
	// Buttons is the number of buttons the maker lists for the model, or zero
	// if it depends on the paired device.
	Buttons int
}

// products is the model table. Product ids come from vendor forum posts and
// open-source drivers. The report descriptor determines the motion layout for
// both listed and unlisted products.
var products = []Product{
	{VendorID: VendorLogitech, ProductID: 0xc621, Name: "Spaceball 5000", Buttons: 12},
	{VendorID: VendorLogitech, ProductID: 0xc626, Name: "SpaceNavigator", Buttons: 2},
	{VendorID: Vendor3Dconnexion, ProductID: 0xc62b, Name: "SpaceMouse Pro", Buttons: 15},
	{VendorID: Vendor3Dconnexion, ProductID: 0xc62e, Name: "SpaceMouse Wireless (cabled)", Buttons: 2},
	{VendorID: Vendor3Dconnexion, ProductID: 0xc632, Name: "SpaceMouse Pro Wireless (receiver)", Buttons: 15},
	{VendorID: Vendor3Dconnexion, ProductID: 0xc633, Name: "SpaceMouse Enterprise", Buttons: 31},
	{VendorID: Vendor3Dconnexion, ProductID: 0xc635, Name: "SpaceMouse Compact", Buttons: 2},
	{VendorID: Vendor3Dconnexion, ProductID: 0xc652, Name: "3Dconnexion Universal Receiver", Buttons: 0},
}

// Products returns a copy of the model table.
func Products() []Product { return slices.Clone(products) }

// Lookup returns the table entry for a vendor and product id.
func Lookup(vendorID, productID uint16) (Product, bool) {
	for _, p := range products {
		if p.VendorID == vendorID && p.ProductID == productID {
			return p, true
		}
	}
	return *new(Product), false
}

// VendorIDs returns the vendor ids a page asks the browser to list.
func VendorIDs() []uint16 { return []uint16{Vendor3Dconnexion, VendorLogitech} }
