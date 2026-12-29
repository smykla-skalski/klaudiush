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
	real := func(path string) string {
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
		Expect(real(root)).To(Equal(real(repo)))
	})

	It("falls back to the project root outside a repository", func() {
		dir := GinkgoT().TempDir()

		root, err := ResolveRulesRoot(dir)
		Expect(err).NotTo(HaveOccurred())
		Expect(root).To(Equal(dir))
	})
})
