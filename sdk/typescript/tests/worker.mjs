import { serve } from "../src/index.ts";

const handlers = {
  "test.echo.v1": (input, settings) => ({
    input,
    prefix: settings.prefix ?? "",
  }),
  "test.wait.v1": (_input, _settings, signal) =>
    new Promise((resolve) => {
      const timer = setTimeout(() => resolve("late"), 5000);
      signal.addEventListener(
        "abort",
        () => {
          clearTimeout(timer);
          resolve(null);
        },
        { once: true },
      );
    }),
  "test.large.v1": () => "x".repeat(256 * 1024 + 1),
};

void serve("example.test-ts", "1.0.0", handlers).catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
