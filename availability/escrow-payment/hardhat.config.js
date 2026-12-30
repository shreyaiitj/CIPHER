require("@nomicfoundation/hardhat-toolbox");

const path = require("path");
const { subtask } = require("hardhat/config");
const { TASK_COMPILE_SOLIDITY_GET_SOURCE_PATHS } = require("hardhat/builtin-tasks/task-names");

subtask(TASK_COMPILE_SOLIDITY_GET_SOURCE_PATHS).setAction(async (args, hre, runSuper) => {
  const sourcePaths = await runSuper(args);
  return sourcePaths.filter((sourcePath) => {
    const relativePath = path.relative(__dirname, sourcePath).replace(/\\/g, "/");
    return !relativePath.startsWith("escrow/test/") &&
      !relativePath.startsWith("escrow/lib/") &&
      !relativePath.startsWith("escrow/out/");
  });
});

module.exports = {
  solidity: {
    version: "0.8.20",
    settings: { optimizer: { enabled: true, runs: 200 } }
  },
  paths: {
    sources: "./escrow",
    tests: "./solidity-tests",
    cache: "./.hardhat-cache",
    artifacts: "./artifacts"
  },
  networks: {
    localhost: { url: "http://127.0.0.1:8545" }
  }
};
