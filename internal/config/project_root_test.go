package config

import (
	"os"
	"path/filepath"

	gogit "github.com/go-git/go-git/v6"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func initGitRepo(dir string) {
	_, err := gogit.PlainInit(dir, false)
	Expect(err).NotTo(HaveOccurred())
}

var _ = Describe("ResolveProjectRoot", func() {
	It("returns the walked-up project config root from a nested subdirectory", func() {
		_, homeDir, projectRoot, workDir := newWalkupLoader(2)

		DeferCleanup(func() { os.RemoveAll(homeDir) })

		writeConfigAt(projectRoot, "version = 1\n")

		root, err := ResolveProjectRootWithDirs(homeDir, workDir)
		Expect(err).NotTo(HaveOccurred())
		Expect(root).To(Equal(projectRoot))
	})

	It("falls back to the git repository root when no project config exists", func() {
		homeDir, err := os.MkdirTemp("", "project-root-home-")
		Expect(err).NotTo(HaveOccurred())

		DeferCleanup(func() { os.RemoveAll(homeDir) })

		projectRoot := filepath.Join(homeDir, "projects", "git-only")
		workDir := filepath.Join(projectRoot, "sub", "dir")
		Expect(os.MkdirAll(workDir, 0o755)).To(Succeed())
		initGitRepo(projectRoot)

		root, err := ResolveProjectRootWithDirs(homeDir, workDir)
		Expect(err).NotTo(HaveOccurred())
		Expect(root).To(Equal(projectRoot))
	})

	It("prefers the project config root over the outer git repository root", func() {
		homeDir, err := os.MkdirTemp("", "project-root-home-")
		Expect(err).NotTo(HaveOccurred())

		DeferCleanup(func() { os.RemoveAll(homeDir) })

		repoRoot := filepath.Join(homeDir, "projects", "monorepo")
		projectRoot := filepath.Join(repoRoot, "apps", "service")
		workDir := filepath.Join(projectRoot, "sub")
		Expect(os.MkdirAll(workDir, 0o755)).To(Succeed())
		initGitRepo(repoRoot)
		writeConfigAt(projectRoot, "version = 1\n")

		root, err := ResolveProjectRootWithDirs(homeDir, workDir)
		Expect(err).NotTo(HaveOccurred())
		Expect(root).To(Equal(projectRoot))
	})

	It("falls back to the current work directory when no config or git repo exists", func() {
		homeDir, err := os.MkdirTemp("", "project-root-home-")
		Expect(err).NotTo(HaveOccurred())

		DeferCleanup(func() { os.RemoveAll(homeDir) })

		workDir := filepath.Join(homeDir, "scratch", "nested")
		Expect(os.MkdirAll(workDir, 0o755)).To(Succeed())

		root, err := ResolveProjectRootWithDirs(homeDir, workDir)
		Expect(err).NotTo(HaveOccurred())
		Expect(root).To(Equal(workDir))
	})
})

var _ = Describe("ResolveRulesRoot", func() {
	resolve := func(path string) string {
		resolved, err := filepath.EvalSymlinks(path)
		Expect(err).NotTo(HaveOccurred())

		return resolved
	}

	It("returns the repository root even under a shared parent config", func() {
		parent := GinkgoT().TempDir()
		repo := filepath.Join(parent, "repo")
		Expect(os.MkdirAll(filepath.Join(repo, "sub"), 0o700)).To(Succeed())
		Expect(os.MkdirAll(filepath.Join(parent, ProjectConfigDir), 0o700)).To(Succeed())

		_, err := gogit.PlainInit(repo, false)
		Expect(err).NotTo(HaveOccurred())

		root, err := ResolveRulesRoot(filepath.Join(repo, "sub"))
		Expect(err).NotTo(HaveOccurred())
		Expect(resolve(root)).To(Equal(resolve(repo)))
	})

	It("does not move to the home directory for a config kept there", func() {
		home := GinkgoT().TempDir()
		GinkgoT().Setenv("HOME", home)
		Expect(os.MkdirAll(filepath.Join(home, ProjectConfigDir), 0o700)).To(Succeed())
		Expect(os.WriteFile(filepath.Join(home, ProjectConfigDir, ProjectConfigFile), nil, 0o600)).
			To(Succeed())

		// With an XDG global config the legacy file counts as a project one.
		GinkgoT().Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
		global := filepath.Join(home, ".config", "klaudiush")
		Expect(os.MkdirAll(global, 0o700)).To(Succeed())
		Expect(os.WriteFile(filepath.Join(global, ProjectConfigFile), nil, 0o600)).To(Succeed())

		dir := filepath.Join(home, "scratch")
		Expect(os.MkdirAll(dir, 0o700)).To(Succeed())

		root, err := ResolveRulesRoot(dir)
		Expect(err).NotTo(HaveOccurred())
		Expect(resolve(root)).To(Equal(resolve(dir)))
	})

	It("keeps the directory itself outside a repository", func() {
		home := GinkgoT().TempDir()
		GinkgoT().Setenv("HOME", home)
		dir := filepath.Join(home, "plain")
		Expect(os.MkdirAll(dir, 0o700)).To(Succeed())

		root, err := ResolveRulesRoot(dir)
		Expect(err).NotTo(HaveOccurred())
		Expect(resolve(root)).To(Equal(resolve(dir)))
	})
})
