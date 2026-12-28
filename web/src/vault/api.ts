import { useQuery, useQueryClient } from "@tanstack/react-query";
import createClient from "openapi-fetch";
import { unwrap } from "../api/client";
import type { components, paths } from "./schema";

type S = components["schemas"];
export type State = S["State"];
export type Me = S["Me"];
export type Field = S["Field"];
export type Driver = S["Driver"];
export type Values = S["Values"];
export type Ceiling = S["Ceiling"];
export type Service = S["Service"];
export type ServiceCheck = S["ServiceCheck"];
export type PasswordState = S["PasswordState"];
export type Package = S["Package"];
export type PackageWrite = S["PackageWrite"];
export type VaultRequest = S["Request"];
export type Access = S["Access"];
export type Standing = S["Standing"];
export type StandingAdd = S["StandingAdd"];
export type Coadmin = S["Coadmin"];
export type CoadminWrite = S["CoadminWrite"];
export type ClientInfo = S["ClientInfo"];
export type Passkey = S["Passkey"];
export type LogEntry = S["LogEntry"];
export type Challenge = S["Challenge"];
export type Confirmation = S["Confirmation"];
export type Confirmed = S["Confirmed"];
export type Done = S["Done"];

/** The vault serves this page itself, so it is asked at the same address. */
export const vault = createClient<paths>({
  baseUrl: typeof window !== "undefined" ? window.location.origin : "",
  fetch: (request) => globalThis.fetch(request),
});

/** What waits and what is open change without this page: a co-admin acts, and time runs. */
const OFTEN = 5_000;

export const useVaultState = () => useQuery({ queryKey: ["state"], queryFn: () => unwrap(vault.GET("/api/v1/state")), refetchInterval: OFTEN });
export const useMe = () => useQuery({ queryKey: ["me"], queryFn: () => unwrap(vault.GET("/api/v1/me")), refetchInterval: 60_000 });
/** knows is false between a start of the vault and its first opening: until then there is nothing to ask it. */
export const useWaiting = (knows = true) =>
  useQuery({ enabled: knows, queryKey: ["requests"], queryFn: () => unwrap(vault.GET("/api/v1/requests", { params: { query: { status: "waiting" } } })), refetchInterval: OFTEN });
export const useOpenAccesses = (knows = true) =>
  useQuery({ enabled: knows, queryKey: ["accesses", "open"], queryFn: () => unwrap(vault.GET("/api/v1/accesses", { params: { query: { open: true } } })), refetchInterval: OFTEN });
export const useAllAccesses = () => useQuery({ queryKey: ["accesses", "all"], queryFn: () => unwrap(vault.GET("/api/v1/accesses", { params: { query: {} } })) });
export const useStanding = () => useQuery({ queryKey: ["standing"], queryFn: () => unwrap(vault.GET("/api/v1/standing")), refetchInterval: 30_000 });
export const useDrivers = () => useQuery({ queryKey: ["drivers"], queryFn: () => unwrap(vault.GET("/api/v1/drivers")), staleTime: Infinity });
export const useServices = () => useQuery({ queryKey: ["services"], queryFn: () => unwrap(vault.GET("/api/v1/services")), refetchInterval: 30_000 });
export const usePackages = () => useQuery({ queryKey: ["packages"], queryFn: () => unwrap(vault.GET("/api/v1/packages")), refetchInterval: 30_000 });
export const useCoadmins = () => useQuery({ queryKey: ["coadmins"], queryFn: () => unwrap(vault.GET("/api/v1/coadmins")) });
export const useClients = () => useQuery({ queryKey: ["clients"], queryFn: () => unwrap(vault.GET("/api/v1/clients")) });
export const usePasskeys = () => useQuery({ queryKey: ["passkeys"], queryFn: () => unwrap(vault.GET("/api/v1/passkeys")) });

/** Asks for everything again: one thing done here often changes several lists. */
export function useRefresh() {
  const qc = useQueryClient();
  return () => qc.invalidateQueries();
}
