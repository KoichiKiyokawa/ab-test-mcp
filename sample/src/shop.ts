import { createContext, createMemo, createSignal, useContext } from "solid-js";
import { z } from "zod";
import { findProduct, shippingFee, type Product } from "./catalog";

const cartLine = z.object({ id: z.string(), quantity: z.number().int().positive() });
const member = z.object({ id: z.string(), name: z.string(), email: z.email() });
export const paymentMethods = ["カード（デモ）", "代金引換（デモ）"] as const;
const order = z.object({
  id: z.string(),
  date: z.iso.datetime(),
  memberId: z.string().nullable(),
  lines: z.array(cartLine.extend({ name: z.string(), price: z.number().int().nonnegative() })),
  subtotal: z.number().int().positive(),
  shipping: z.number().int().nonnegative(),
  payment: z.enum(paymentMethods),
});
const shopData = z.object({
  cart: z.array(cartLine),
  members: z.array(member),
  memberId: z.string().nullable(),
  orders: z.array(order),
});

type ShopData = z.infer<typeof shopData>;
export type Member = z.infer<typeof member>;
export type Order = z.infer<typeof order>;
type Payment = Order["payment"];

export const demoMember: Member = { id: "demo", name: "山田 花子", email: "hanako@example.com" };
const storageKey = "abflow-ec-sample-v1";

function loadShop(): ShopData {
  try {
    const saved = localStorage.getItem(storageKey);
    if (saved) {
      const parsed = shopData.safeParse(JSON.parse(saved));
      if (parsed.success) return parsed.data;
    }
  } catch {
    // The demo still works for the current page when browser storage is unavailable.
  }
  return { cart: [], members: [demoMember], memberId: null, orders: [] };
}

export function createShop() {
  const [data, setData] = createSignal(loadShop());

  function save(next: ShopData) {
    setData(next);
    try {
      localStorage.setItem(storageKey, JSON.stringify(next));
    } catch {
      // Keep the in-memory state when the browser blocks local storage.
    }
  }

  const activeMember = createMemo(() => data().members.find(({ id }) => id === data().memberId));
  const cart = createMemo(() => data().cart.flatMap((line) => {
    const product = findProduct(line.id);
    if (!product) return [];
    return [{ product, quantity: line.quantity }];
  }));
  const cartCount = createMemo(() => cart().reduce((sum, line) => sum + line.quantity, 0));
  const subtotal = createMemo(() => cart().reduce((sum, line) => sum + line.product.price * line.quantity, 0));

  function inventory(product: Product) {
    const sold = data().orders.reduce((total, entry) => total + entry.lines.reduce((sum, line) =>
      sum + (line.id === product.id ? line.quantity : 0), 0), 0);
    return Math.max(0, product.stock - sold);
  }

  function quantityOf(id: string) {
    return cart().find((line) => line.product.id === id)?.quantity ?? 0;
  }

  function setQuantity(product: Product, requested: number) {
    const quantity = Math.min(inventory(product), Math.max(0, requested));
    const previous = data();
    const remaining = previous.cart.filter((line) => line.id !== product.id);
    const next = quantity === 0
      ? remaining
      : previous.cart.some((line) => line.id === product.id)
        ? previous.cart.map((line) => line.id === product.id ? { id: product.id, quantity } : line)
        : [...remaining, { id: product.id, quantity }];
    save({ ...previous, cart: next });
  }

  function signIn(email: string) {
    const previous = data();
    const existing = previous.members.find((entry) => entry.email === email.trim().toLowerCase());
    if (!existing) return false;
    save({ ...previous, memberId: existing.id });
    return true;
  }

  function register(name: string, email: string) {
    const previous = data();
    const parsed = member.safeParse({ id: crypto.randomUUID(), name: name.trim(), email: email.trim().toLowerCase() });
    if (!parsed.success || !parsed.data.name || previous.members.some((entry) => entry.email === parsed.data.email)) return false;
    save({ ...previous, members: [...previous.members, parsed.data], memberId: parsed.data.id });
    return true;
  }

  function placeOrder(payment: Payment) {
    const lines = cart();
    if (lines.length === 0 || lines.some(({ product, quantity }) => quantity > inventory(product))) return;
    const previous = data();
    const total = subtotal();
    const entry: Order = {
      id: crypto.randomUUID(),
      date: new Date().toISOString(),
      memberId: previous.memberId,
      lines: lines.map(({ product, quantity }) => ({ id: product.id, name: product.name, price: product.price, quantity })),
      subtotal: total,
      shipping: shippingFee(total),
      payment,
    };
    save({ ...previous, cart: [], orders: [entry, ...previous.orders] });
    return entry.id;
  }

  return {
    activeMember, cart, cartCount, subtotal, inventory, quantityOf, setQuantity, signIn, register, placeOrder,
    signOut: () => save({ ...data(), memberId: null }),
    orderById: (id: string | null) => data().orders.find((entry) => entry.id === id &&
      (entry.memberId === null || entry.memberId === data().memberId)),
    accountOrders: () => data().orders.filter((entry) => entry.memberId !== null && entry.memberId === data().memberId),
  };
}

export const ShopContext = createContext<ReturnType<typeof createShop>>();

export function useShop() {
  const shop = useContext(ShopContext);
  if (!shop) throw new Error("Shop context is missing");
  return shop;
}
