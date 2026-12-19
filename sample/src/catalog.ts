export const categories = [
  { id: "kitchen", name: "キッチン", description: "毎日の食卓と台所に。", productId: "mug" },
  { id: "storage", name: "収納・生活雑貨", description: "使う場所に、使うものを。", productId: "basket" },
  { id: "stationery", name: "文具", description: "書く時間のための道具。", productId: "notebook" },
] as const;

export type Category = (typeof categories)[number]["id"];

export type Product = {
  id: string;
  name: string;
  category: Category;
  price: number;
  stock: number;
  position: string;
  material: string;
  size: string;
  description: string;
  keywords: string;
};

export const products: readonly Product[] = [
  {
    id: "mug", name: "白釉のマグカップ", category: "kitchen", price: 1980, stock: 12,
    position: "0% 0%", material: "陶器", size: "直径 8.5 cm × 高さ 8 cm・約 280 ml",
    description: "白い釉薬から細かな土の粒がのぞく、やわらかな色合いのマグカップです。ほどよい厚みで、朝のコーヒーや食後のお茶に使えます。",
    keywords: "コップ カップ コーヒー 食器 しろ マグ",
  },
  {
    id: "tray", name: "オークの木製トレー", category: "kitchen", price: 2860, stock: 8,
    position: "50% 0%", material: "天然木（オーク）", size: "幅 28 cm × 奥行 18 cm",
    description: "朝食やお茶を運ぶのにちょうどいい木のトレーです。縁が少し立ち上がっているので、食器を持ち運ぶときにも使いやすい形です。",
    keywords: "お盆 木 トレイ 朝食 食器",
  },
  {
    id: "towel", name: "コットンのフェイスタオル", category: "storage", price: 1320, stock: 20,
    position: "100% 0%", material: "綿 100%", size: "幅 34 cm × 長さ 80 cm・1枚",
    description: "洗うたびに肌になじむ、落ち着いたセージ色のタオルです。ほどよい厚みで、洗面台や台所の手拭きにも使えます。",
    keywords: "タオル 洗面 布 緑 手拭き",
  },
  {
    id: "basket", name: "ラタンの収納バスケット", category: "storage", price: 3300, stock: 5,
    position: "0% 100%", material: "籐（ラタン）", size: "幅 30 cm × 奥行 21 cm × 高さ 13 cm",
    description: "タオルや読みかけの本をまとめられる、取っ手付きのバスケットです。棚から引き出しやすく、部屋を移動するときもそのまま持ち運べます。",
    keywords: "かご 籠 収納 バスケット 棚",
  },
  {
    id: "notebook", name: "布張りのA5ノート", category: "stationery", price: 1540, stock: 14,
    position: "50% 100%", material: "紙・綿布", size: "A5・128ページ・無地",
    description: "深い緑の布で表紙を張った、無地のノートです。日々のメモや旅の記録を、罫線を気にせず書けます。",
    keywords: "ノート メモ 手帳 日記 紙 文房具",
  },
  {
    id: "glass", name: "琥珀色のリブグラス", category: "kitchen", price: 1650, stock: 0,
    position: "100% 100%", material: "ガラス", size: "直径 7 cm × 高さ 9 cm・約 230 ml",
    description: "細い縦の溝が光を受けてきらめく、琥珀色のグラスです。水や冷たいお茶を入れて、毎日の食卓で楽しめます。",
    keywords: "グラス タンブラー 琥珀 コップ ガラス 食器",
  },
];

export function findProduct(id: string | undefined) {
  return products.find((product) => product.id === id);
}

export function categoryName(id: string) {
  return categories.find((category) => category.id === id)?.name ?? "すべての商品";
}

const currency = new Intl.NumberFormat("ja-JP", { style: "currency", currency: "JPY" });

export const yen = (amount: number) => currency.format(amount);
export const freeShippingAt = 5000;
export const shippingFee = (subtotal: number) => subtotal === 0 || subtotal >= freeShippingAt ? 0 : 550;
