import createClient from "openapi-fetch";
import type { components, paths } from "./schema";

export type Schemas = components["schemas"];
export type Project = Schemas["Project"];
export type ProjectDetail = Schemas["ProjectDetail"];
export type Plan = Schemas["Plan"];
export type PlanStatus = Schemas["PlanStatus"];
export type PlanDocument = Schemas["PlanDocument"];
export type Item = Schemas["Item"];
export type ItemStatus = Schemas["ItemStatus"];
export type Decision = Schemas["Decision"];
export type DecisionOption = Schemas["DecisionOption"];
export type Delivery = NonNullable<Schemas["Delivery"]>;
export type Message = Schemas["Message"];
export type Session = Schemas["Session"];
export type SessionState = Schemas["SessionState"];
export type AipmEvent = Schemas["Event"];
export type Overview = Schemas["Overview"];
export type Attention = Schemas["Attention"];
export type ResolveMatch = Schemas["ResolveMatch"];
export type WakeResult = Schemas["WakeResult"];
export type Todo = Schemas["Todo"];
export type Queue = Schemas["Queue"];
export type QueueEntry = Schemas["QueueEntry"];
export type Catchup = Schemas["Catchup"];
export type CatchupProject = Schemas["CatchupProject"];
export type ProjectNews = Schemas["ProjectNews"];
export type NewsItem = Schemas["NewsItem"];
export type Rounds = Schemas["Rounds"];
export type RoundStop = Schemas["RoundStop"];
export type Sendoff = Schemas["Sendoff"];
export type SendoffProject = Schemas["SendoffProject"];
export type SendoffOutlook = Schemas["SendoffOutlook"];
export type SendoffHandover = Schemas["SendoffHandover"];
export type SendoffResult = Schemas["SendoffResult"];
export type SaidBefore = Schemas["SaidBefore"];
export type Pairing = Schemas["Pairing"];
export type HouseRule = Schemas["HouseRule"];
export type HouseRules = Schemas["HouseRules"];
export type HouseRulesSaved = Schemas["HouseRulesSaved"];
export type RuleScope = Schemas["RuleScope"];
export type RuleSuggestion = Schemas["RuleSuggestion"];
export type RulesReach = Schemas["RulesReach"];
export type RulesStanding = Schemas["RulesStanding"];
export type RulesVersion = Schemas["RulesVersion"];
export type ProjectRules = Schemas["ProjectRules"];
export type SharedServer = Schemas["SharedServer"];
export type AgentToken = Schemas["AgentToken"];
export type SignedInBrowser = Schemas["SignedInBrowser"];
export type VaultAsk = Schemas["VaultAsk"];
export type VaultLink = Schemas["VaultLink"];
export type VaultShut = Schemas["VaultShut"];

/**
 * Same-origin client: the UI is served by the AIPM server itself. The origin is spelled out
 * so requests are absolute, and fetch is looked up per call so tests can replace it.
 */
export const api = createClient<paths>({
  baseUrl: typeof window !== "undefined" ? window.location.origin : "",
  fetch: (request) => globalThis.fetch(request),
});

export class ApiError extends Error {
  status: number;
  code: string;
  constructor(status: number, code: string, message: string) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
  }
}

interface FetchResult<T> {
  data?: T;
  error?: unknown;
  response: Response;
}

/** Turn an openapi-fetch result into data or a thrown ApiError. */
export async function unwrap<T>(pending: Promise<FetchResult<T>>): Promise<T> {
  const { data, error, response } = await pending;
  if (error !== undefined || !response.ok) {
    const body = (error as Partial<Schemas["Error"]> | undefined)?.error;
    throw new ApiError(
      response.status,
      body?.code ?? `http_${response.status}`,
      body?.message ?? (response.statusText || `Request failed (${response.status})`),
    );
  }
  return data as T;
}

/**
 * AIPM itself says that there is no such thing, or no longer. A 404 without its code comes from
 * something in between, such as a proxy, and says nothing about the thing.
 */
export function isOver(err: unknown): boolean {
  return err instanceof ApiError && err.status === 404 && err.code === "not_found";
}

/**
 * For a request that a person waits for: gives it up when the server stays silent. A connection
 * can be dead without the browser noticing, and the request would then arrive minutes later.
 */
export function inTime(): AbortSignal {
  return AbortSignal.timeout(15_000);
}

/** The request was given up. Whether it arrived is not known. */
export function isLate(err: unknown): boolean {
  return err instanceof DOMException && (err.name === "TimeoutError" || err.name === "AbortError");
}

export function errorMessage(err: unknown): string {
  if (err instanceof ApiError) return err.message;
  if (isLate(err)) return "The AIPM server did not answer in time.";
  if (err instanceof Error) {
    // What Chrome, Safari and Firefox say when there is no connection.
    return /^(Failed to fetch|Load failed|NetworkError\b.*)$/.test(err.message) ? "Cannot reach the AIPM server." : err.message;
  }
  return "Something went wrong.";
}
