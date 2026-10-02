import { FileQuestion, Home, Activity } from "lucide-react";
import { Link, useLocation } from "react-router-dom";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { PATHS } from "@/router/paths";

export function NotFoundPage() {
  const location = useLocation();
  return (
    <div className="mx-auto flex min-h-[70vh] max-w-3xl flex-col justify-center gap-7">
      <div className="flex h-12 w-12 items-center justify-center rounded-lg border border-cyan-500/25 bg-cyan-500/10 text-cyan-300">
        <FileQuestion />
      </div>
      <div>
        <p className="font-mono text-xs uppercase tracking-widest text-cyan-300">
          404 / Route not found
        </p>
        <h1 className="mt-2 text-3xl font-bold">
          This page is outside the explorer
        </h1>
        <p className="mt-3 text-sm text-muted-foreground">
          Check the address or return to a known page.
        </p>
        <code className="mt-4 block truncate rounded-md border border-border bg-muted/20 px-3 py-2 font-mono text-xs text-cyan-300/80">
          {location.pathname}
        </code>
      </div>
      <div className="grid gap-3 sm:grid-cols-2">
        <Card>
          <CardContent>
            <Link to={PATHS.dashboard} className="flex items-center gap-3">
              <Home className="h-5 w-5 text-cyan-300" />
              <span>
                <strong className="block text-sm">Dashboard</strong>
                <small className="text-muted-foreground">
                  View recent evidence metrics
                </small>
              </span>
            </Link>
          </CardContent>
        </Card>
        <Card>
          <CardContent>
            <Link to={PATHS.auditRecords} className="flex items-center gap-3">
              <Activity className="h-5 w-5 text-cyan-300" />
              <span>
                <strong className="block text-sm">Audit records</strong>
                <small className="text-muted-foreground">
                  Browse mediated items
                </small>
              </span>
            </Link>
          </CardContent>
        </Card>
      </div>
      <Button asChild className="w-fit">
        <Link to={PATHS.dashboard}>Back to dashboard</Link>
      </Button>
    </div>
  );
}
