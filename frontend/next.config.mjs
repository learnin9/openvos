import { PHASE_DEVELOPMENT_SERVER } from "next/constants.js";

export default (phase) => phase === PHASE_DEVELOPMENT_SERVER
  ? {
      devIndicators: false,
      async rewrites() {
        return [{ source: "/api/:path*", destination: "http://127.0.0.1:8080/api/:path*" }];
      },
    }
  : { output: "export" };
