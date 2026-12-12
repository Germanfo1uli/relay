export default {
  output: "export",
  experimental: { agentUpgrade: false },
  trailingSlash: true,
  ...(process.env.RELAY_FIXTURE_HOST
    ? { allowedDevOrigins: [process.env.RELAY_FIXTURE_HOST] }
    : {}),
};
