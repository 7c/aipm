import "@fontsource-variable/atkinson-hyperlegible-mono/wght.css";
import "@fontsource-variable/atkinson-hyperlegible-next/wght.css";
import "@fontsource-variable/atkinson-hyperlegible-next/wght-italic.css";
import "@fontsource-variable/fredoka/wght.css";
import "./styles.css";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { MutationCache, QueryCache, QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createBrowserRouter, RouterProvider } from "react-router-dom";
import { ApiError } from "./api/client";
import { keys } from "./api/queries";
import { catchLoginLink } from "./lib/loginLink";
import { LiveProvider } from "./live";
import { routes } from "./router";

// "Not signed in" from any request (the session ended, or was signed out elsewhere) asks the
// server who we are again; the app then shows the sign-in page.
const askWhoWeAre = (err: unknown) => {
  if (err instanceof ApiError && err.status === 401) void queryClient.invalidateQueries({ queryKey: keys.me });
};
const queryClient: QueryClient = new QueryClient({
  queryCache: new QueryCache({ onError: askWhoWeAre }),
  mutationCache: new MutationCache({ onError: askWhoWeAre }),
  defaultOptions: {
    queries: {
      staleTime: 5_000,
      retry: (failures, err) => failures < 1 && !(err instanceof ApiError && err.status < 500),
      refetchOnWindowFocus: true,
    },
  },
});

// Before the router looks at the address, so that it never holds the secret of the link.
catchLoginLink();
const router = createBrowserRouter(routes);

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <LiveProvider>
        <RouterProvider router={router} />
      </LiveProvider>
    </QueryClientProvider>
  </StrictMode>,
);
