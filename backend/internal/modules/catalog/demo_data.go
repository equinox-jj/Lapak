package catalog

import "image/color"

type (
	demoItem struct {
		group, category string
		name            string // ends the product name
		description     string
		materials       [5]string
		sizes           []string // empty for one size
		price           int64    // rupiah, of the smallest size
		sizeStep        int64    // how much more each larger size costs
		weight          int      // grams
		drawing         []mark
	}

	demoColor struct {
		name  string
		value color.RGBA
	}
)

var (
	demoStyles = [10]string{
		"Classic", "Everyday", "Handmade", "Minimal", "Vintage", "Weekend",
		"Coastal", "Village", "Studio", "Heritage",
	}

	demoColors = []demoColor{
		{"terracotta", color.RGBA{0xB8, 0x5C, 0x3E, 0xFF}},
		{"indigo", color.RGBA{0x34, 0x47, 0x8C, 0xFF}},
		{"moss", color.RGBA{0x5F, 0x74, 0x46, 0xFF}},
		{"sand", color.RGBA{0xC9, 0xA8, 0x73, 0xFF}},
		{"charcoal", color.RGBA{0x3C, 0x40, 0x4A, 0xFF}},
		{"plum", color.RGBA{0x7A, 0x3F, 0x63, 0xFF}},
		{"teal", color.RGBA{0x2F, 0x7B, 0x7D, 0xFF}},
	}

	clothingSizes = []string{"S", "M", "L", "XL"}
	shoeSizes     = []string{"38", "40", "42", "44"}

	demoItems = []demoItem{
		{
			group: "Fashion", category: "T-Shirts", name: "T-Shirt",
			description: "A relaxed T-shirt with a round neck, soft from the first day.",
			materials:   [5]string{"Cotton", "Linen", "Bamboo", "Jersey", "Slub"},
			sizes:       clothingSizes, price: 89_000, sizeStep: 5_000, weight: 200, drawing: drawShirt,
		},
		{
			group: "Fashion", category: "Batik", name: "Shirt",
			description: "A batik shirt for the office and for weddings, with matched seams.",
			materials:   [5]string{"Parang Batik", "Kawung Batik", "Mendung Batik", "Truntum Batik", "Sekar Batik"},
			sizes:       clothingSizes, price: 185_000, sizeStep: 10_000, weight: 260, drawing: drawShirt,
		},
		{
			group: "Fashion", category: "Sneakers", name: "Sneaker",
			description: "A light sneaker with a rubber sole and a padded collar.",
			materials:   [5]string{"Canvas", "Suede", "Knit", "Leather", "Denim"},
			sizes:       shoeSizes, price: 279_000, weight: 800, drawing: drawShoe,
		},
		{
			group: "Fashion", category: "Sandals", name: "Sandal",
			description: "A sandal with a shaped footbed that holds up on wet streets.",
			materials:   [5]string{"Leather", "Rubber", "Cork", "Jute", "Woven"},
			sizes:       shoeSizes, price: 119_000, weight: 450, drawing: drawShoe,
		},
		{
			group: "Fashion", category: "Hats", name: "Hat",
			description: "A hat with a wide brim for the garden, the beach and the market.",
			materials:   [5]string{"Pandan", "Straw", "Canvas", "Felt", "Corduroy"},
			price:       75_000, weight: 150, drawing: drawHat,
		},
		{
			group: "Bags", category: "Backpacks", name: "Backpack",
			description: "A backpack with a laptop sleeve and two side pockets.",
			materials:   [5]string{"Canvas", "Nylon", "Leather", "Waxed", "Ripstop"},
			price:       249_000, weight: 700, drawing: drawBag,
		},
		{
			group: "Bags", category: "Totes", name: "Tote Bag",
			description: "A tote bag that carries a week of vegetables without complaint.",
			materials:   [5]string{"Canvas", "Ikat", "Jute", "Denim", "Lurik"},
			price:       65_000, weight: 180, drawing: drawBag,
		},
		{
			group: "Bags", category: "Wallets", name: "Wallet",
			description: "A slim wallet with six card slots and room for notes.",
			materials:   [5]string{"Leather", "Cork", "Canvas", "Suede", "Woven"},
			price:       99_000, weight: 90, drawing: drawBox,
		},
		{
			group: "Kitchen", category: "Mugs", name: "Mug",
			description: "A 300 ml mug with a handle that fits three fingers.",
			materials:   [5]string{"Stoneware", "Ceramic", "Enamel", "Porcelain", "Clay"},
			price:       55_000, weight: 350, drawing: drawMug,
		},
		{
			group: "Kitchen", category: "Bowls", name: "Bowl",
			description: "A deep bowl for noodles, soup or fruit.",
			materials:   [5]string{"Stoneware", "Teak", "Coconut", "Ceramic", "Mango Wood"},
			price:       48_000, weight: 400, drawing: drawBowl,
		},
		{
			group: "Kitchen", category: "Cutting Boards", name: "Cutting Board",
			description: "A solid cutting board, oiled by hand and safe for food.",
			materials:   [5]string{"Teak", "Acacia", "Bamboo", "Mahogany", "Suar"},
			price:       110_000, weight: 1200, drawing: drawBoard,
		},
		{
			group: "Kitchen", category: "Teapots", name: "Teapot",
			description: "A teapot for four cups, with a strainer inside the spout.",
			materials:   [5]string{"Ceramic", "Clay", "Enamel", "Stoneware", "Porcelain"},
			price:       145_000, weight: 900, drawing: drawTeapot,
		},
		{
			group: "Home", category: "Lamps", name: "Table Lamp",
			description: "A table lamp with a warm light and a cloth cable.",
			materials:   [5]string{"Rattan", "Teak", "Brass", "Paper", "Bamboo"},
			price:       225_000, weight: 1300, drawing: drawLamp,
		},
		{
			group: "Home", category: "Cushions", name: "Cushion Cover",
			description: "A cushion cover of 45 by 45 cm with a hidden zip.",
			materials:   [5]string{"Ikat", "Linen", "Velvet", "Tenun", "Cotton"},
			price:       69_000, weight: 160, drawing: drawCushion,
		},
		{
			group: "Home", category: "Baskets", name: "Basket",
			description: "A basket for laundry, toys or a plant that needs a home.",
			materials:   [5]string{"Rattan", "Water Hyacinth", "Seagrass", "Bamboo", "Pandan"},
			sizes:       []string{"S", "M", "L"}, price: 95_000, sizeStep: 40_000, weight: 600, drawing: drawBowl,
		},
		{
			group: "Home", category: "Vases", name: "Vase",
			description: "A vase that looks finished with a single branch.",
			materials:   [5]string{"Clay", "Glass", "Ceramic", "Teak Root", "Stoneware"},
			price:       85_000, weight: 750, drawing: drawVase,
		},
		{
			group: "Stationery", category: "Notebooks", name: "Notebook",
			description: "An A5 notebook with 160 pages that open flat.",
			materials:   [5]string{"Dotted", "Lined", "Plain", "Kraft", "Batik"},
			price:       45_000, weight: 260, drawing: drawBook,
		},
		{
			group: "Stationery", category: "Pencil Cases", name: "Pencil Case",
			description: "A pencil case with one large pocket and one small one.",
			materials:   [5]string{"Canvas", "Lurik", "Leather", "Denim", "Felt"},
			price:       39_000, weight: 80, drawing: drawBox,
		},
		{
			group: "Food", category: "Coffee", name: "Coffee Beans",
			description: "Whole beans, roasted in small batches the week they are sent.",
			materials:   [5]string{"Gayo", "Toraja", "Kintamani", "Flores", "Mandheling"},
			sizes:       []string{"200 g", "500 g"}, price: 79_000, sizeStep: 95_000, weight: 550, drawing: drawPouch,
		},
		{
			group: "Food", category: "Tea", name: "Tea",
			description: "Loose leaf tea from the highlands, in a bag that closes again.",
			materials:   [5]string{"Jasmine", "Black", "Green", "Oolong", "Rosella"},
			price:       35_000, weight: 120, drawing: drawPouch,
		},
	}
)
