module.exports = {
  apps: [
    {
      name: "anaya-music",
      script: "./start.sh",
      cwd: __dirname,
      interpreter: "bash",
      instances: 1,
      exec_mode: "fork",
      autorestart: true,
      watch: false,
      min_uptime: "10s",
      max_restarts: 20,
      restart_delay: 4000,
      kill_timeout: 8000,
      max_memory_restart: "512M",
      time: true,
      env: {
        NODE_ENV: "production"
      },
      out_file: "./logs/pm2-out.log",
      error_file: "./logs/pm2-err.log",
      merge_logs: true
    }
  ]
};
