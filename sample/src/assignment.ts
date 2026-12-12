const visitorKey = "abflow-ec-visitor-id";
let visitorID: string | undefined;

function getVisitorID() {
  if (visitorID) return visitorID;
  visitorID = crypto.randomUUID();
  try {
    const saved = localStorage.getItem(visitorKey);
    if (saved) visitorID = saved;
    else localStorage.setItem(visitorKey, visitorID);
  } catch {
    // Keep the ID for this page when browser storage is unavailable.
  }
  return visitorID;
}

export async function getHomeGroup(): Promise<0 | 1> {
  try {
    const response = await fetch("/api/assignment", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ user_id: getVisitorID() }),
      signal: AbortSignal.timeout(3000),
    });
    if (response.ok) {
      const body: unknown = await response.json();
      if (body && typeof body === "object" && "group" in body && body.group === 1) return 1;
    }
  } catch {
    // The storefront remains usable when the assignment API is unavailable.
  }
  return 0;
}
