import { fetch } from "void/client";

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

export function getHomeGroup() {
  return getGroup("home-cta");
}

export function getProductDetailGroup() {
  return getGroup("product-detail-layout");
}

export async function getGroup(placement: string): Promise<0 | 1> {
  try {
    const assignment = await fetch("/api/assignment", {
      method: "POST",
      body: { user_id: getVisitorID(), placement },
      timeout: 3000,
    });
    return assignment.group === 1 ? 1 : 0;
  } catch {
    // The storefront remains usable when the assignment API is unavailable.
    return 0;
  }
}
